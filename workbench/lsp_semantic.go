package workbench

import (
	"encoding/json"
	"io"
	"slices"
	"sort"
	"strings"
	"text/scanner"
	"time"

	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/syntax"
	"github.com/onix-engine/onix/text/piecetree"
	"github.com/pencode-labs/pencode/lsp"
)

type pencodeSemanticTokens struct {
	session            *pencodeLanguageSession
	theme              *syntax.Theme
	baseSource         piecetree.Snapshot
	resultID           string
	data               []uint32
	tokens             []lsp.SemanticToken
	spans, merged      []scene.TextSpan2D
	requested, version int
	baseRevision       uint64
}
type pencodeSemanticProvider struct {
	Legend struct {
		TokenTypes     []string `json:"tokenTypes"`
		TokenModifiers []string `json:"tokenModifiers"`
	} `json:"legend"`
	Full  json.RawMessage `json:"full"`
	Range bool            `json:"range"`
}

func languageSymbolAction(doc *pencodeLanguageDocument, offset int) string {
	if doc == nil || doc.file == nil || doc.semantic == nil || doc.semantic.session == nil || doc.semantic.session.client == nil || doc.semantic.version != doc.version || doc.content != doc.file.snapshot() {
		return "textDocument/definition"
	}
	var provider pencodeSemanticProvider
	if json.Unmarshal(doc.semantic.session.client.Capabilities["semanticTokensProvider"], &provider) != nil {
		return "textDocument/definition"
	}
	var declarationModifiers uint32
	for i, modifier := range provider.Legend.TokenModifiers {
		if i >= 32 {
			break
		}
		if modifier == "declaration" || modifier == "definition" {
			declarationModifiers |= 1 << i
		}
	}
	if declarationModifiers == 0 {
		return "textDocument/definition"
	}
	for _, token := range doc.semantic.tokens {
		if token.Start <= offset && offset < token.End {
			if token.Modifiers&declarationModifiers != 0 {
				return "textDocument/references"
			}
			break
		}
	}
	return "textDocument/definition"
}

func languageDefinitionIsClickedSymbol(job pencodeLanguageJob, encoding lsp.PositionEncoding, rows []pencodeLanguageRow) bool {
	for _, row := range rows {
		if row.location == nil || row.location.URI != job.uri {
			continue
		}
		start, err := lsp.OffsetAt(job.content, row.location.Range.Start, encoding)
		if err != nil {
			continue
		}
		end, err := lsp.OffsetAt(job.content, row.location.Range.End, encoding)
		if err == nil && start <= job.offset && job.offset < end {
			return true
		}
	}
	return false
}

func (model *workspaceModel) scheduleLanguageSemantic() {
	state := model.languages
	if state == nil {
		return
	}
	var active *pencodeLanguageDocument
	if model.textEditorActive() {
		active = state.documents[model.activeFile()]
	}
	if state.semanticDocument != active {
		if previous := state.semanticDocument; previous != nil {
			previous.semantic = nil
		}
		state.semanticDocument = active
	}
	if tab := model.languageDiffTab(); tab != nil {
		for _, file := range tab.languageFiles {
			model.scheduleDocumentSemantic(state.documents[file])
		}
	} else {
		model.scheduleDocumentSemantic(active)
	}
}

func (model *workspaceModel) scheduleDocumentSemantic(doc *pencodeLanguageDocument) {
	if doc == nil {
		return
	}
	state := model.languages
	for _, server := range state.servers {
		session := state.sessions[pencodeLanguageKey{doc.root, server.ID, doc.pane}]
		if session == nil || session.client == nil || session.failed || !session.client.Capabilities.Has("semanticTokensProvider") || doc.servers[session].version != doc.version {
			continue
		}
		if doc.semantic != nil && doc.semantic.session == session && doc.semantic.requested == doc.version {
			return
		}
		var provider pencodeSemanticProvider
		if json.Unmarshal(session.client.Capabilities["semanticTokensProvider"], &provider) != nil || len(provider.Legend.TokenTypes) == 0 {
			return
		}
		if doc.semantic == nil || doc.semantic.session != session {
			doc.semantic = &pencodeSemanticTokens{session: session}
		}
		semantic := doc.semantic
		if semantic.requested == doc.version {
			return
		}
		if model.highlightPending && time.Now().Before(model.highlightDue) {
			if model.app != nil && model.app.WakeAt != nil {
				model.app.WakeAt(model.highlightDue)
			}
			return
		}
		method := "textDocument/semanticTokens/full"
		params := map[string]any{"textDocument": lsp.TextDocumentIdentifier{URI: doc.uri}}
		if len(provider.Full) == 0 || string(provider.Full) == "false" {
			if !provider.Range {
				return
			}
			method = "textDocument/semanticTokens/range"
			end, _ := lsp.PositionAt(doc.content, doc.content.Len(), session.client.Encoding)
			params["range"] = lsp.Range{End: end}
		} else if semantic.resultID != "" {
			var full struct {
				Delta bool `json:"delta"`
			}
			_ = json.Unmarshal(provider.Full, &full)
			if full.Delta {
				method += "/delta"
				params["previousResultId"] = semantic.resultID
			}
		}
		job := pencodeLanguageJob{document: doc, uri: doc.uri, content: doc.content, version: doc.version, method: method, params: params, semantic: true}
		select {
		case session.jobs <- job:
			semantic.requested = doc.version
		default:
		}
		return
	}
}
func (model *workspaceModel) acceptLanguageSemantic(event pencodeLanguageEvent) {
	job := event.job
	doc := job.document
	if doc == nil || doc.semantic == nil || doc.semantic.session != event.session || doc.version != job.version || doc.file.snapshot() != job.content || !doc.seen || event.err != nil {
		return
	}
	var result struct {
		lsp.SemanticTokens
		Edits []lsp.SemanticTokensEdit `json:"edits"`
	}
	if json.Unmarshal(event.result, &result) != nil {
		return
	}
	semantic := doc.semantic
	data := result.Data
	if result.Edits != nil {
		var err error
		data, err = lsp.ApplySemanticDelta(semantic.data, result.Edits)
		if err != nil {
			return
		}
	}
	if len(data) > 5*pencodeHighlightCacheSpanLimit {
		return
	}
	var provider pencodeSemanticProvider
	_ = json.Unmarshal(event.session.client.Capabilities["semanticTokensProvider"], &provider)
	tokens, err := lsp.DecodeSemanticTokens(semantic.tokens, data, doc.content, event.session.client.Encoding, len(provider.Legend.TokenTypes))
	if err != nil {
		return
	}
	semantic.tokens = tokens
	semantic.data = data
	semantic.resultID = result.ResultID
	semantic.version = doc.version
	model.semanticPaintRevision++
	semantic.theme = nil
	semantic.baseSource = piecetree.Snapshot{}
}
func semanticScope(name string) string {
	switch name {
	case "namespace":
		return "entity.name.namespace"
	case "type", "class", "enum", "interface", "struct", "typeParameter":
		return "entity.name.type"
	case "parameter":
		return "variable.parameter"
	case "variable":
		return "variable.other"
	case "property":
		return "variable.other.property"
	case "enumMember":
		return "constant.other.enum"
	case "function", "method":
		return "entity.name.function"
	case "macro":
		return "entity.name.function.preprocessor"
	case "keyword", "modifier":
		return "keyword"
	case "comment":
		return "comment"
	case "string":
		return "string"
	case "number":
		return "constant.numeric"
	case "regexp":
		return "string.regexp"
	case "operator":
		return "keyword.operator"
	case "decorator":
		return "entity.name.function.decorator"
	}
	return "variable.other"
}
func (model *workspaceModel) languageHighlight(base []scene.TextSpan2D) []scene.TextSpan2D {
	state := model.languages
	if state == nil {
		return base
	}
	return model.documentLanguageHighlight(state.documents[model.activeFile()], base, model.highlightPaintRevision)
}
func (model *workspaceModel) documentLanguageHighlight(doc *pencodeLanguageDocument, base []scene.TextSpan2D, revision uint64) []scene.TextSpan2D {
	if doc == nil || doc.semantic == nil || doc.content != doc.file.snapshot() || doc.semantic.version != doc.version {
		return base
	}
	semantic := doc.semantic
	// Parsing replaces temporary edit colors without changing the source text.
	if semantic.theme == model.syntaxTheme && semantic.baseSource == doc.content && semantic.baseRevision == revision {
		return semantic.merged
	}
	if semantic.theme != model.syntaxTheme {
		var provider pencodeSemanticProvider
		_ = json.Unmarshal(semantic.session.client.Capabilities["semanticTokensProvider"], &provider)
		colors := make([]graphics.ColorRGBA, len(provider.Legend.TokenTypes))
		goNamespace := -1
		for i, name := range provider.Legend.TokenTypes {
			colors[i] = pencodeSyntaxColor(model.syntaxTheme.Resolve(semanticScope(name)).Foreground)
			if name == "namespace" && strings.HasSuffix(doc.file.Path, ".go") {
				goNamespace = i
			}
		}
		var header *scanner.Scanner
		if goNamespace >= 0 {
			header = new(scanner.Scanner).Init(io.NewSectionReader(doc.content, 0, int64(doc.content.Len())))
			header.Error = func(*scanner.Scanner, string) {} // Incomplete source is normal while editing.
		}
		pathStart, pathEnd := 0, 0
		semantic.spans = slices.Grow(semantic.spans[:0], len(semantic.tokens))
		for _, token := range semantic.tokens {
			// gopls identifies package names inside import strings. Keep the
			// lexical path color while retaining the token for navigation.
			if int(token.Type) == goNamespace {
				for pathEnd >= 0 && pathEnd <= token.Start {
					pathStart, pathEnd = nextGoImportPath(header)
				}
				if pathStart < token.Start && token.End < pathEnd {
					continue
				}
			}
			semantic.spans = appendPencodeSpan(semantic.spans, scene.TextSpan2D{Start: token.Start, End: token.End, Color: colors[token.Type]})
		}
	}
	semantic.merged = overlayLanguageSpans(semantic.merged[:0], base, semantic.spans)
	semantic.theme = model.syntaxTheme
	semantic.baseSource = doc.content
	semantic.baseRevision = revision
	return semantic.merged
}

// Only import declarations can contain string literals before the first Go
// type, variable, constant or function declaration. Offsets include the quotes.
func nextGoImportPath(header *scanner.Scanner) (int, int) {
	for {
		switch header.Scan() {
		case scanner.String, scanner.RawString:
			return header.Offset, header.Pos().Offset
		case scanner.Ident:
			switch header.TokenText() {
			case "type", "var", "const", "func":
				return 0, -1
			}
		case '(', ')', ';', '.':
		default:
			return 0, -1
		}
	}
}

// Both lists are sorted and disjoint. A single sweep splits syntax spans only
// where semantic spans override them, retaining punctuation and comments.
func overlayLanguageSpans(dst, base, overlay []scene.TextSpan2D) []scene.TextSpan2D {
	if len(overlay) == 0 {
		return append(dst, base...)
	}
	// Links and bracket pairs only touch a few spans. Copy the already
	// coalesced prefix and suffix in bulk, merging at the two boundaries.
	i, cursor := 0, 0
	if len(overlay) <= 2 {
		// Splitting a single base span adds at most two entries.
		dst = slices.Grow(dst, len(base)+2*len(overlay))
		i = sort.Search(len(base), func(j int) bool { return base[j].End > overlay[0].Start })
		dst = append(dst, base[:i]...)
	} else {
		dst = slices.Grow(dst, max(len(base), len(overlay)))
	}
	for _, semantic := range overlay {
		for i < len(base) && base[i].End <= semantic.Start {
			span := base[i]
			span.Start = max(span.Start, cursor)
			if span.Start < span.End {
				dst = appendPencodeSpan(dst, span)
			}
			cursor = max(cursor, span.End)
			i++
		}
		if i < len(base) && base[i].Start < semantic.Start {
			prefix := base[i]
			prefix.Start = max(prefix.Start, cursor)
			prefix.End = semantic.Start
			if prefix.Start < prefix.End {
				dst = appendPencodeSpan(dst, prefix)
			}
		}
		dst = appendPencodeSpan(dst, semantic)
		cursor = semantic.End
		for i < len(base) && base[i].End <= cursor {
			i++
		}
	}
	if i < len(base) {
		span := base[i]
		span.Start = max(span.Start, cursor)
		dst = appendPencodeSpan(dst, span)
		dst = append(dst, base[i+1:]...)
	}
	return dst
}
