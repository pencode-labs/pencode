package workbench

import (
	"sort"

	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/syntax"
	engineui "github.com/onix-engine/onix/ui"
)

// Comparison documents share the editor's background parser. Only immutable
// paint data stays with a tab; switching panes never retains additional trees.
type sourceHighlight struct {
	theme       *syntax.Theme
	definitions *syntax.Definitions
	source      string
	spans       []scene.TextSpan2D
	styles      []string
	lineStarts  []int
	revision    uint64
	ready       bool
}

func (t *sourceTab) sourceText(side int) string {
	switch side {
	case 0:
		return t.Local
	case 1:
		if t.editable() {
			return t.Result
		}
		return t.Incoming
	default:
		return t.Result
	}
}

func (m *workspaceModel) renderSourceHighlight() {
	tab := m.sourceState().activeTab()
	if tab == nil || tab.Binary || tab.SubmoduleSummary != "" || tab.overviewTab() {
		return
	}
	m.ensureSyntaxTheme()
	count := 2
	if tab.Kind == "merge" {
		count = 3
	}
	for side := range count {
		h := &tab.Highlight[side]
		source := tab.sourceText(side)
		if h.ready && h.source == source && h.theme == m.syntaxTheme && h.definitions == m.syntaxDefinitions {
			continue
		}
		// The working tree often already has paint in the ordinary editor.
		// Copy only paint data; the cache and comparison retain separate buffers.
		if tab.Kind != "merge" && (side == 0 || tab.DiffContent == source) {
			if file := m.files[tab.Path]; file != nil {
				if cached, ok := m.highlightCache.get(file, m.syntaxTheme, m.syntaxDefinitions); ok && cached.source.Equal(snapshotText(source)) {
					h.spans = append(h.spans[:0], cached.spans...)
					h.source, h.theme, h.definitions, h.ready = source, m.syntaxTheme, m.syntaxDefinitions, true
					h.revision++
					continue
				}
			}
		}
		job := m.highlightRequest
		if job.sourceDoc != h || job.source != source || job.theme != m.syntaxTheme || job.definitions != m.syntaxDefinitions {
			m.submitHighlightJob(pencodeHighlightJob{
				sourceDoc: h, path: tab.Path, source: source, snapshot: side != 2 && (side == 0 || !tab.editable()),
				lineStyles: tab.Kind == "merge", diff: side == 1 && tab.editable() && tab.DiffContent != source, diffBase: tab.Local,
			})
		}
		return // The single parser processes the active tab's panes in order.
	}
}

func (m *workspaceModel) acceptSourceHighlight(result *pencodeHighlightResult) bool {
	job := result.job
	tab := m.sourceState().activeTab()
	if tab == nil || job.revision != m.highlightRevision || job.theme != m.syntaxTheme || job.definitions != m.syntaxDefinitions {
		return false
	}
	if g := tab.graph; g != nil {
		h := g.pending
		if h == nil || job.sourceDoc != h {
			return false
		}
		g.pending = nil
		h.theme, h.definitions, h.ready = job.theme, job.definitions, true
		h.spans, result.spans = result.spans, h.spans
		h.lineStarts, result.lineStarts = result.lineStarts, h.lineStarts
		h.styles, result.sourceStyles = result.sourceStyles, h.styles
		m.scheduleSyntaxMemoryRelease()
		return true
	}
	for side := range tab.Highlight {
		h := &tab.Highlight[side]
		if job.sourceDoc != h || job.source != tab.sourceText(side) {
			continue
		}
		h.revision++
		h.source, h.theme, h.definitions, h.ready = job.source, job.theme, job.definitions, true
		h.spans = append(h.spans[:0], result.spans...)
		h.lineStarts = append(h.lineStarts[:0], result.lineStarts...)
		clear(h.styles)
		h.styles = append(h.styles[:0], result.sourceStyles...)
		if job.diff {
			if result.diffErr == nil {
				previous := tab.diffStorage()
				tab.applyDiffView(result.diffView)
				result.diffView = previous
				result.diffInline.changes = nil
			} else {
				m.sourceState().Notice = result.diffErr.Error()
			}
		}
		m.scheduleSyntaxMemoryRelease()
		return true
	}
	return false
}

// Source line numbers map the aligned diff rows back to original byte offsets,
// preserving multiline comments/strings and UTF-8 through inserted blank rows.
func (h *sourceHighlight) renderLine(b *sourceVNodeView, text string, number, byteOffset int) {
	if !h.ready || number <= 0 || number > len(h.lineStarts) {
		b.content(text)
		return
	}
	start := h.lineStarts[number-1] + byteOffset
	end, offset := start+len(text), start
	first := sort.Search(len(h.spans), func(i int) bool { return h.spans[i].End > start })
	emit := func(from, to int, style string) {
		b.openKey("span", uint64(from-start+1))
		if style != "" {
			b.attr("style", style)
		}
		b.content(text[from-start : to-start])
		b.close()
	}
	for i := first; i < len(h.spans) && h.spans[i].Start < end; i++ {
		span := h.spans[i]
		from, to := max(offset, span.Start), min(end, span.End)
		if from > offset {
			emit(offset, from, "")
		}
		if to > from {
			emit(from, to, h.styles[i])
		}
		offset = max(offset, to)
	}
	if offset < end {
		emit(offset, end, "")
	}
}

func (m *workspaceModel) syncSourceMergePaint(world *module.Content) {
	s := m.sourceState()
	tab := s.activeTab()
	if tab == nil || tab.Kind != "merge" || tab.Binary {
		return
	}
	control, ok := world.HTMLControl(m.surface, "sc-merge-result")
	if !ok {
		return
	}
	entity, ok := world.FindPart[engineui.ValuePart, scene.Text2D](control)
	if !ok {
		return
	}
	value := world.Mut[scene.Text2D](entity)
	field, _ := world.Get[engineui.TextField](control)
	h := &tab.Highlight[2]
	var spans []scene.TextSpan2D
	if h.ready && h.source == field.Value && h.theme == m.syntaxTheme && h.definitions == m.syntaxDefinitions {
		spans = h.spans
	}
	paint := pencodeOverlayPaintKey(m, field.Value, spans, 0, 0)
	paint.paint = h.revision
	s.mergeEditor.syncPaint(value, field, spans, paint)
}
