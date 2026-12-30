package workbench

import (
	"context"
	"encoding/json"
	"path"
	"path/filepath"
	"time"

	"github.com/onix-engine/onix/text/piecetree"
	"github.com/pencode-labs/pencode/lsp"
)

const graphDefaultDepth = 1

type graphDirection uint8

const (
	graphUp graphDirection = 1 << iota
	graphDown
	graphBoth = graphUp | graphDown
)

type graphTarget struct {
	doc     *graphDocument
	symbol  graphSymbol
	seen    graphDirection
	changed bool
}

type graphRequest struct {
	index     int
	depth     uint32
	direction graphDirection
}

type graphKey struct {
	doc *graphDocument
	at  lsp.Position
}

type graphSite struct {
	from, to, row, offset int
	direction             graphDirection // zero for non-call references
}

type graphDelta struct {
	err                           error
	nodes                         []graphNode
	sites                         []graphSite
	options                       []string
	changes                       []graphRegion
	skipped                       int
	partial, done, paused, choose bool
}

// The queue follows callers upstream and callees downstream independently.
// Changing direction at every hop would pull in unrelated siblings and users
// of widely shared helpers. Each declaration is visited once per direction.
type graphScan struct {
	sourceRepository
	drafts                            map[string]piecetree.Snapshot
	clients                           map[int]*lsp.Client
	docs                              map[string]*graphDocument
	index                             map[graphKey]int
	output                            chan graphDelta
	resume                            chan struct{}
	wake                              func()
	project, revision, base, snapshot string
	scope                             graphScope
	files                             []sourceFile
	launches                          []languageLaunch
	targets                           []graphTarget
	queue                             []graphRequest
	delta                             graphDelta
}

func (b *graphScan) send() bool {
	select {
	case <-b.Context.Done():
		return false
	case b.output <- b.delta:
		b.delta = graphDelta{}
		if b.wake != nil {
			b.wake()
		}
		return true
	}
}

func (b *graphScan) run() {
	// Shut down private language sessions before releasing their source tree.
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		for _, c := range b.clients {
			if c != nil {
				_ = c.Shutdown(ctx)
			}
		}
		if b.snapshot != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = b.Backend.CloseGitSnapshot(ctx, b.snapshot)
		}
	}()
	b.clients = make(map[int]*lsp.Client)
	b.docs = make(map[string]*graphDocument)
	b.index = make(map[graphKey]int)
	var err error
	if !b.scope.fromFiles && b.revision != "" {
		b.files, err = b.commitFiles(b.revision)
		b.base = b.revision + "^"
	} else if !b.scope.fromFiles {
		var status sourceSnapshot
		status, err = b.fileStatus()
		b.files = status.Files
		if status.HasHead {
			b.base = "HEAD"
		}
	}
	if err != nil {
		b.delta.err, b.delta.done = err, true
		b.send()
		return
	}
	if len(b.files) != 0 && b.scope.group == "" {
		b.selectChanges()
		if b.delta.choose {
			b.delta.done = true
			b.send()
			return
		}
	}
	if !b.seedFiles() {
		return
	}
	for i := 0; i < len(b.queue); i++ {
		if b.Context.Err() != nil {
			return
		}
		if i > 0 && i%100 == 0 {
			b.delta.paused = true
			if !b.send() {
				return
			}
			select {
			case <-b.Context.Done():
				return
			case <-b.resume:
			}
		}
		b.expand(b.queue[i])
		if (len(b.delta.nodes) > 0 || len(b.delta.sites) > 0) && !b.send() {
			return
		}
	}
	b.delta.done = true
	b.send()
}

func (b *graphScan) node(d *graphDocument, s graphSymbol, focus, column int, direction graphDirection, depth uint32) int {
	at := s.SelectionRange.Start
	if s.Name == "" {
		at = lsp.Position{Line: focus, Character: -1}
		direction = 0
	}
	key := graphKey{d, at}
	id, exists := b.index[key]
	if !exists {
		id = len(b.targets)
		b.index[key] = id
		changed := column == 0 && d.file.changed
		b.targets = append(b.targets, graphTarget{doc: d, symbol: s, changed: changed})
		name := s.Name
		if name == "" {
			name = path.Base(d.file.path)
		}
		anchor, offset := focus, 0
		if !changed && s.Name != "" && at.Line >= 0 && at.Line < len(d.rowIndex) {
			anchor = d.rowIndex[at.Line]
			offset = d.lineOffset(anchor, at.Character)
		}
		b.delta.nodes = append(b.delta.nodes, graphNode{file: d.file, name: name, focus: focus, anchor: anchor, anchorOffset: offset, column: column, depth: depth})
		b.addBlock(d, s, id)
		// Register the first symbol before indexing other edits on its card.
		if !d.placed {
			d.column, d.placed = column, true
			if column != 0 {
				b.addEdits(d, depth)
			}
		}
	}
	// The queue is breadth-first across all roots. Count symbol hops, not
	// layout columns: several consecutive calls may share a single card.
	if !b.scope.full && depth >= graphDefaultDepth {
		return id
	}
	t := &b.targets[id]
	if d.client == nil {
		if !d.file.deleted && !d.file.rows[focus].commentOnly {
			b.delta.partial = true
		}
		return id
	}
	if !s.Kind.callable() {
		direction &= graphUp
	}
	if next := direction &^ t.seen; next != 0 {
		t.seen |= next
		b.queue = append(b.queue, graphRequest{index: id, depth: depth, direction: next})
	}
	return id
}

func (b *graphScan) call(c *lsp.Client, method string, params, out any) bool {
	ctx, cancel := context.WithTimeout(b.Context, 15*time.Second)
	defer cancel()
	if err := c.Call(ctx, method, params, out); err != nil {
		b.delta.partial = true
		return false
	}
	return true
}

// A single popular symbol can yield thousands of locations. Publish in
// bounded batches so the first callers are usable while files are loading.
func (b *graphScan) keepScanning() bool {
	return b.Context.Err() == nil && (len(b.delta.sites) < 128 || b.send())
}

func (b *graphScan) documentRoot() string {
	if b.snapshot != "" {
		return b.snapshot
	}
	return b.Root
}

func (b *graphScan) document(uri lsp.URI) *graphDocument {
	name, err := uri.Path()
	if err != nil {
		return nil
	}
	relative, err := filepath.Rel(b.documentRoot(), filepath.FromSlash(name))
	if err != nil || !filepath.IsLocal(relative) {
		return nil
	}
	relative = filepath.ToSlash(relative)
	if b.scope.only && !b.scope.contains(relative) {
		return nil
	}
	d, seen := b.docs[relative]
	if !seen {
		var err error
		d, err = b.review(relative, b.change(relative))
		b.register(relative, d, err)
	}
	// A file with comment-only edits may still contain a real caller.
	if d != nil && d.deferSymbols {
		b.loadSymbols(d)
	}
	return d
}

func (b *graphScan) expand(q graphRequest) {
	t := b.targets[q.index]
	c := t.doc.client
	params := lsp.TextDocumentPositionParams{TextDocument: lsp.TextDocumentIdentifier{URI: t.doc.uri}, Position: t.symbol.SelectionRange.Start}
	const prepare = "textDocument/prepareCallHierarchy"
	if t.symbol.Kind.callable() && c.Supports(prepare, "callHierarchyProvider") {
		var items []json.RawMessage
		if b.call(c, prepare, params, &items) {
			for _, item := range items {
				if q.direction&graphUp != 0 {
					b.calls(q, t, item, true)
				}
				if q.direction&graphDown != 0 {
					b.calls(q, t, item, false)
				}
			}
		}
	} else if q.direction&graphDown != 0 {
		b.delta.partial = true
	}
	if q.direction&graphUp == 0 {
		return
	}
	if !c.Supports("textDocument/references", "referencesProvider") {
		b.delta.partial = true
		return
	}
	var refs []lsp.Location
	request := struct {
		Context map[string]bool `json:"context"`
		lsp.TextDocumentPositionParams
	}{map[string]bool{"includeDeclaration": false}, params}
	if !b.call(c, "textDocument/references", request, &refs) {
		return
	}
	for _, ref := range refs {
		if !b.keepScanning() {
			return
		}
		d := b.document(ref.URI)
		line := ref.Range.Start.Line
		if d == nil || line < 0 || line >= len(d.rowIndex) || d == t.doc && ref.Range.Start == params.Position || d.inComment(ref.Range.Start) {
			continue
		}
		from := b.node(d, d.owner(line), d.rowIndex[line], min(-1, t.doc.column-1), graphUp, q.depth+1)
		b.delta.sites = append(b.delta.sites, graphSite{from: from, to: q.index, row: d.rowIndex[line], offset: d.lineOffset(d.rowIndex[line], ref.Range.Start.Character)})
	}
}

type graphCallItem struct {
	URI lsp.URI
	graphSymbol
}

type graphCall struct {
	FromRanges []lsp.Range
	From, To   graphCallItem
}

func (b *graphScan) calls(q graphRequest, t graphTarget, item json.RawMessage, incoming bool) {
	method := "callHierarchy/outgoingCalls"
	if incoming {
		method = "callHierarchy/incomingCalls"
	}
	var calls []graphCall
	// Servers may attach opaque data to the prepared item. Round-trip it intact.
	if !b.call(t.doc.client, method, map[string]json.RawMessage{"item": item}, &calls) {
		return
	}
	for _, call := range calls {
		if !b.keepScanning() {
			return
		}
		// Outgoing hierarchy results cover the enclosing declaration. Drop
		// unrelated sites before opening the target or scheduling descendants.
		if !incoming && (t.changed || len(call.FromRanges) != 0) {
			call.FromRanges = t.doc.callSites(call.FromRanges, t.changed)
			if len(call.FromRanges) == 0 {
				continue
			}
		}
		other, col, dir := call.To, max(1, t.doc.column+1), graphDown
		if incoming {
			other, col, dir = call.From, min(-1, t.doc.column-1), graphUp
		}
		d := b.document(other.URI)
		line := other.SelectionRange.Start.Line
		if d == nil || line < 0 || line >= len(d.rowIndex) {
			continue
		}
		if incoming && len(call.FromRanges) != 0 {
			call.FromRanges = d.callSites(call.FromRanges, false)
			if len(call.FromRanges) == 0 {
				continue
			}
		}
		s := d.owner(line)
		if s.Name == "" {
			s = other.graphSymbol
		}
		focus := d.rowIndex[line]
		if incoming && len(call.FromRanges) != 0 {
			if l := call.FromRanges[0].Start.Line; l >= 0 && l < len(d.rowIndex) {
				focus = d.rowIndex[l]
			}
		}
		from, to, source := q.index, b.node(d, s, focus, col, dir, q.depth+1), t.doc
		if incoming {
			from, to, source = to, q.index, d
		}
		// Some providers include variable initializers as incoming calls.
		if incoming && !s.Kind.callable() {
			dir = 0
		}
		if len(call.FromRanges) == 0 {
			b.delta.sites = append(b.delta.sites, graphSite{from: from, to: to, row: -1, direction: dir})
		}
		for _, site := range call.FromRanges {
			if n := site.Start.Line; n >= 0 && n < len(source.rowIndex) {
				b.delta.sites = append(b.delta.sites, graphSite{from: from, to: to, row: source.rowIndex[n], offset: source.lineOffset(source.rowIndex[n], site.Start.Character), direction: dir})
			}
		}
	}
}

// Keep each call once even when its LSP range spans several edited lines.
// A continuation-only edit is anchored to the first affected visual line.
func (d *graphDocument) callSites(sites []lsp.Range, changed bool) []lsp.Range {
	kept := sites[:0]
	for _, site := range sites {
		if d.inComment(site.Start) {
			continue
		}
		if !changed {
			kept = append(kept, site)
			continue
		}
		last := site.End.Line
		if site.End.Character == 0 {
			last--
		}
		last = min(max(site.Start.Line, last), len(d.rowIndex)-1)
		for line := site.Start.Line; line >= 0 && line <= last; line++ {
			if row := d.file.rows[d.rowIndex[line]]; row.kind == sourceAdded && !row.commentOnly {
				if line != site.Start.Line {
					site.Start = lsp.Position{Line: line}
				}
				kept = append(kept, site)
				break
			}
		}
	}
	return kept
}
