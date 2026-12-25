package workbench

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/onix-engine/onix/syntax"
	"github.com/pencode-labs/pencode/internal/parallel"
	"github.com/pencode-labs/pencode/lsp"
)

// Only immutable review rows cross to the UI. ASTs, indexes and language
// documents are owned by the scan and released when traversal ends.
type graphFile struct {
	path, previousPath, current, previous string
	rows                                  []graphLine
	deleted, changed                      bool
}

type graphLine struct {
	text        string
	number      int
	kind        sourceDiffKind
	commentOnly bool
}

type graphDocument struct {
	client               *lsp.Client
	file                 *graphFile
	uri                  lsp.URI
	symbols              []graphSymbol
	comments             graphComments
	owners               []int // innermost declaration index + 1 at each worktree line
	rowIndex             []int // worktree line to review row, including preceding deletions
	column               int
	placed, deferSymbols bool
}

type graphSymbol struct {
	Name           string
	Range          lsp.Range
	SelectionRange lsp.Range
	Kind           int
}

func (s graphSymbol) callable() bool {
	return s.Kind == 6 || s.Kind == 9 || s.Kind == 12 // method, constructor, function
}

func (s graphSymbol) endLine() int {
	end := s.Range.End.Line
	if s.Range.End.Character > 0 || end == s.Range.Start.Line {
		end++
	}
	return end
}

func (d *graphDocument) declare(s graphSymbol) {
	if s.Name == "" || s.SelectionRange.Start.Line < 0 || s.SelectionRange.Start.Line >= len(d.owners) {
		return
	}
	end := s.endLine()
	d.symbols = append(d.symbols, s)
	for i := max(0, s.Range.Start.Line); i < min(end, len(d.owners)); i++ {
		d.owners[i] = len(d.symbols)
	}
}

func (d *graphDocument) owner(line int) graphSymbol {
	if line >= 0 && line < len(d.owners) && d.owners[line] != 0 {
		return d.symbols[d.owners[line]-1]
	}
	return graphSymbol{}
}

// Resolve LSP character units before the UI splits a logical line into slots.
func (d *graphDocument) lineOffset(row, character int) int {
	if character <= 0 || row >= len(d.file.rows) {
		return 0
	}
	encoding := lsp.UTF16
	if d.client != nil {
		encoding = d.client.Encoding
	}
	text := d.file.rows[row].text
	offset, _ := lsp.OffsetAt(text, lsp.Position{Character: character}, encoding)
	return min(offset, max(0, len(text)-1))
}

func (d *graphDocument) goDeclarations() {
	if d.file.deleted || len(d.owners) == 0 || !strings.HasSuffix(d.file.path, ".go") {
		return
	}
	set := token.NewFileSet()
	tree, _ := parser.ParseFile(set, d.file.path, d.file.current, parser.SkipObjectResolution)
	if tree == nil {
		return
	}
	enc := lsp.UTF16
	if d.client != nil {
		enc = d.client.Encoding
	}
	position := func(pos token.Pos) lsp.Position {
		p := set.PositionFor(pos, false)
		if p.Line <= 0 || p.Line > len(d.owners) {
			return lsp.Position{}
		}
		row := d.file.rows[d.rowIndex[p.Line-1]]
		at, _ := lsp.PositionAt(row.text, p.Column-1, enc)
		at.Line = p.Line - 1
		return at
	}
	add := func(n ast.Node, id *ast.Ident, kind int) {
		d.declare(graphSymbol{Name: id.Name, Kind: kind, Range: lsp.Range{Start: position(n.Pos()), End: position(n.End())}, SelectionRange: lsp.Range{Start: position(id.Pos()), End: position(id.End())}})
	}
	for _, decl := range tree.Decls {
		switch v := decl.(type) {
		case *ast.FuncDecl:
			add(v, v.Name, 12)
		case *ast.GenDecl:
			for _, spec := range v.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					add(s, s.Name, 23)
				case *ast.ValueSpec:
					if len(s.Names) != 0 {
						add(s, s.Names[0], 13)
					}
				}
			}
		}
	}
}

type graphDocumentSymbol struct {
	Location *lsp.Location
	Children []graphDocumentSymbol
	graphSymbol
}

func (d *graphDocument) declarations(items []graphDocumentSymbol) {
	for _, item := range items {
		s := item.graphSymbol
		if item.Location != nil {
			s.Range, s.SelectionRange = item.Location.Range, item.Location.Range
		}
		// Keep callers as owners of their local variables and expressions.
		switch s.Kind {
		case 1, 2, 3, 4: // file, module, namespace, package
		default:
			d.declare(s)
		}
		if !s.callable() {
			d.declarations(item.Children)
		}
	}
}

func (b *graphScan) language(name string) (*lsp.Client, string) {
	name = path.Base(name)
	for i := range b.launches {
		l := &b.launches[i]
		language := l.server.DocumentLanguage(name)
		if language == "" {
			continue
		}
		c, started := b.clients[i]
		if !started {
			ctx, cancel := context.WithTimeout(b.Context, 60*time.Second)
			if b.revision == "" {
				c, _ = l.start(ctx, b.Backend, b.project, nil)
			} else {
				// Do not load launch arguments from a historical .pencode config.
				if b.snapshot == "" && len(b.clients) == 0 {
					b.snapshot, _ = b.Backend.OpenGitSnapshot(ctx, b.Root, b.revision)
				}
				if b.snapshot != "" {
					c, _ = l.server.Start(ctx, b.Backend, b.snapshot, l.values, nil)
				}
			}
			cancel()
			b.clients[i] = c
		}
		return c, language
	}
	return nil, ""
}

func graphText(data []byte) bool {
	return bytes.IndexByte(data, 0) < 0 && utf8.Valid(data)
}

// Review reads only the immutable scan inputs. Keep language sessions, the
// document cache and all graph mutations on the scan goroutine.
func (b *graphScan) review(name string, change *sourceFile) (*graphDocument, error) {
	if b.Context.Err() != nil {
		return nil, nil
	}
	f := &graphFile{path: name, deleted: change != nil && (change.Work == 'D' || change.Index == 'D')}
	var data, old []byte
	var err error
	var text string
	selected := b.scope.fromFiles && b.scope.contains(name)
	draft, dirty := b.drafts[name]
	if dirty {
		text = draft.String()
	} else if !f.deleted {
		if b.scope.group == "staged" {
			data, err = b.objectFile("", name)
		} else if b.revision == "" {
			data, err = b.workFile(name)
		} else {
			data, err = b.objectFile(b.revision, name)
		}
		if err != nil || !graphText(data) {
			if selected {
				return nil, err
			}
			return nil, nil
		}
		text = string(data)
	}
	changed := change != nil
	if selected {
		// A file-menu selection can span nested repositories. Resolve HEAD
		// relative to the file, keeping its project path for LSP and the UI.
		r := b.sourceRepository
		r.Root = filepath.Join(b.Root, filepath.Dir(filepath.FromSlash(name)))
		old, err = r.objectFile("HEAD", "./"+path.Base(name))
		if old == nil && err == nil && dirty {
			old, err = b.workFile(name)
		}
		changed = (old != nil || dirty) && string(old) != text
	} else if change != nil && b.scope.group == "changes" && change.Index != '?' {
		old, err = b.objectFile("", name)
	} else if change != nil && b.base != "" && change.Index != '?' && change.Index != 'A' {
		base := change.Previous
		if base == "" {
			base = name
		}
		f.previousPath = change.Previous
		old, err = b.objectFile(b.base, base)
	}
	if err != nil || !graphText(old) {
		return nil, nil
	}
	base := string(old)
	var patch string
	if changed && len(old) != 0 {
		diff, err := b.Backend.Diff(b.Context, base, text)
		if err != nil {
			return nil, nil
		}
		patch = string(diff)
	}
	d := graphReview(f, text, base, patch, changed)
	// Without a language server the position encoding is already known.
	if len(b.launches) == 0 && !d.deferSymbols {
		d.goDeclarations()
	}
	if b.revision != "" {
		f.previous = base
		if change == nil {
			f.previous = text
		}
	}
	return d, nil
}

func (b *graphScan) register(name string, d *graphDocument, err error) {
	b.docs[name] = d
	if d == nil {
		b.delta.skipped++
		if err != nil {
			b.delta.err = err
		}
	} else if len(b.launches) != 0 && !d.deferSymbols {
		b.loadSymbols(d)
	}
}

func (b *graphScan) loadSymbols(d *graphDocument) {
	d.deferSymbols = false
	if d.file.deleted || len(d.owners) == 0 {
		return
	}
	name, text := d.file.path, d.file.current
	c, language := b.language(name)
	if c != nil {
		d.uri = lsp.FileURI(filepath.Join(b.documentRoot(), filepath.FromSlash(name)))
		ctx, cancel := context.WithTimeout(b.Context, 15*time.Second)
		if c.SyncDocument(ctx, d.uri, language, text, 1) == nil {
			d.client = c
		}
		cancel()
	}
	if strings.HasSuffix(name, ".go") {
		d.goDeclarations()
	} else if d.client != nil && c.Supports("textDocument/documentSymbol", "documentSymbolProvider") {
		var symbols []graphDocumentSymbol
		if b.call(c, "textDocument/documentSymbol", map[string]any{"textDocument": lsp.TextDocumentIdentifier{URI: d.uri}}, &symbols) {
			d.declarations(symbols)
		}
	}
}

func graphReview(f *graphFile, text, old, patch string, changed bool) *graphDocument {
	d := &graphDocument{file: f, deferSymbols: changed}
	f.current, f.changed = text, changed
	var previous graphComments
	if changed && !f.deleted {
		var doc syntax.Document
		previous = graphCommentSpans(&doc, f.path, old)
		d.comments = graphCommentSpans(&doc, f.path, text)
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if text == "" {
		lines = nil
	}
	d.owners = make([]int, len(lines))
	d.rowIndex = make([]int, len(lines))
	f.rows = make([]graphLine, 0, len(lines))
	next := 0
	appendTo := func(end int, kind sourceDiffKind) {
		for ; next < min(end, len(lines)); next++ {
			d.rowIndex[next] = len(f.rows)
			f.rows = append(f.rows, graphLine{text: strings.TrimSuffix(lines[next], "\r"), number: next + 1, kind: kind})
		}
	}
	if changed && old == "" {
		appendTo(len(lines), sourceAdded)
		d.classifyEdits(nil, f.rows, nil)
	} else if patch != "" {
		before := strings.Split(old, "\n")
		for left, right := range sourceHunks(patch) {
			appendTo(right.start, sourceUnchanged)
			first := len(f.rows)
			if left.count > 0 {
				f.previous = old
			}
			for i := left.start; i < left.start+left.count && i < len(before); i++ {
				f.rows = append(f.rows, graphLine{text: strings.TrimSuffix(before[i], "\r"), number: i + 1, kind: sourceDeleted})
			}
			middle := len(f.rows)
			appendTo(right.start+right.count, sourceAdded)
			d.classifyEdits(f.rows[first:middle], f.rows[middle:], previous)
		}
	}
	appendTo(len(lines), sourceUnchanged)
	return d
}

// Treat a pure deletion inside a function as an edit to it, without attributing
// a removed declaration to the next function in the file.
func (b *graphScan) seed(d *graphDocument) {
	rows := d.file.rows
	for i := 0; i < len(rows); {
		if rows[i].kind == sourceUnchanged {
			i++
			continue
		}
		first := i
		deleted := -1
		for i < len(rows) && rows[i].kind == sourceDeleted {
			if deleted < 0 && !rows[i].commentOnly {
				deleted = i
			}
			i++
		}
		// Keep comment-only hunks as review regions without giving them a
		// declaration. In mixed hunks, anchor links on the first code edit.
		for i < len(rows) && rows[i].kind == sourceAdded && rows[i].commentOnly {
			i++
		}
		if i == len(rows) || rows[i].kind != sourceAdded {
			var s graphSymbol
			if deleted >= 0 && i < len(rows) {
				line := rows[i].number - 1
				if next := d.owner(line); next.Range.Start.Line < line {
					s = next
				}
			}
			id := b.node(d, s, max(first, deleted), 0, graphBoth, 0)
			b.delta.changes = append(b.delta.changes, graphRegion{first, i, first, id})
			continue
		}
		for i < len(rows) && rows[i].kind == sourceAdded {
			s := d.owner(rows[i].number - 1)
			// Attach incoming calls to the new code, not a preceding deletion.
			id := b.node(d, s, i, 0, graphBoth, 0)
			for i < len(rows) && rows[i].kind == sourceAdded && (rows[i].commentOnly || d.owner(rows[i].number-1) == s) {
				i++
			}
			b.delta.changes = append(b.delta.changes, graphRegion{first, i, first, id})
			first = i
		}
	}
}

type graphReviewResult struct {
	err  error
	doc  *graphDocument
	path string
}

func (b *graphScan) seedFiles(files []sourceFile) bool {
	n := len(files)
	if b.scope.fromFiles {
		n = len(b.scope.paths)
	}
	if n == 0 {
		return true
	}
	slots := make([]graphReviewResult, min(n, parallel.Width()))
	err := parallel.Ordered(b.Context, slots, func(submit func(int) error) error {
		for i := range n {
			if err := submit(i); err != nil {
				return err
			}
		}
		return nil
	}, func(i int, r *graphReviewResult) {
		var change *sourceFile
		if b.scope.fromFiles {
			r.path = b.scope.paths[i]
		} else {
			change = &files[i]
			r.path = change.Path
		}
		r.doc, r.err = b.review(r.path, change)
	}, func(_ int, r *graphReviewResult) error {
		b.register(r.path, r.doc, r.err)
		if r.doc != nil && r.doc.file.changed {
			b.seed(r.doc)
			if len(b.delta.nodes) != 0 && !b.send() {
				return b.Context.Err()
			}
		}
		return nil
	})
	if err != nil {
		return false
	}
	// Only fall back to a symbol overview when no selected file has edits.
	if !b.scope.fromFiles || len(b.targets) != 0 {
		return true
	}
	for _, name := range b.scope.paths {
		d := b.docs[name]
		if d == nil || d.file.changed {
			continue
		}
		for _, symbol := range d.symbols {
			b.node(d, symbol, d.rowIndex[symbol.SelectionRange.Start.Line], 0, graphBoth, 0)
		}
		if len(b.delta.nodes) > 0 && !b.send() {
			return false
		}
	}
	return true
}
