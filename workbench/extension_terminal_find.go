package workbench

import (
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/textsearch"
)

// The VT row is absolute. The newline offset is relative to retained scrollback.
type extensionTerminalWrap struct{ row, columns, offset int }

func (t *extensionTerminal) recordWrap(row, columns int) {
	// A cursor movement may overwrite an earlier row.
	for n := len(t.wraps); n > 0 && t.wraps[n-1].row >= row; n-- {
		t.wraps = t.wraps[:n-1]
	}
	t.wraps = append(t.wraps, extensionTerminalWrap{row: row, columns: columns})
}

type extensionTerminalFind struct {
	pattern       *textsearch.Pattern
	query, label  string
	matches       []textsearch.Match
	joined        []byte
	offsets       []int
	widths        []float32
	index         int
	focus, reveal bool
}

func (m *workspaceModel) panelFindTarget() *extensionTerminal {
	if panel := m.actions.ui.panel; panel != nil && m.bottom.active == pencodePanelExtension {
		for _, output := range panel.terminals {
			if output.paint.find != nil {
				return output.paint
			}
		}
	}
	return nil
}

func (m *workspaceModel) panelFindShortcut(w *module.Content, state *input.State, goos string) bool {
	panel := m.actions.ui.panel
	if w == nil || m.bottom.active != pencodePanelExtension || panel == nil || len(panel.terminals) == 0 {
		return false
	}
	t := m.panelFindTarget()
	open := m.commandMatches("find", state, goos)
	if !open && t == nil {
		return false
	}
	focused := w.FocusedControl()
	target, _ := w.Get[htmlui.Focusable](focused)
	inBar := t != nil && strings.HasPrefix(target.ID, "panel-find-")
	if !inBar && focused != 0 && target.ID != "panel-close" && !panel.ownsFocus(w) {
		return false
	}
	if open {
		for _, output := range panel.terminals {
			if output.paint.control == focused && focused != 0 {
				if t != nil && t != output.paint {
					t.find = nil
				}
				t = output.paint
				break
			}
		}
		if t == nil {
			t = panel.terminals[0].paint
		}
		if t.find == nil {
			t.find = &extensionTerminalFind{label: "0/0"}
		}
		t.find.focus = true
		if field := w.Ref[engineui.TextField](t.control); field != nil && field.Focused && field.Anchor != field.Caret {
			left, right := pencodeSelectionBytes(field.Value, field.Anchor, field.Caret)
			if value := field.Value[left:right]; !strings.ContainsAny(value, "\r\n") {
				t.search(strings.Clone(value))
				t.find.index = sort.Search(len(t.find.matches), func(i int) bool { return t.find.matches[i].Start >= left })
				t.find.advance(0)
			}
		}
		return true
	}
	switch {
	case m.uiKey(state, input.KeyEscape):
		t.closeFind()
	case m.commandMatches("find-previous", state, goos) || inBar && m.commandMatches("search-previous", state, goos):
		t.find.advance(-1)
	case m.commandMatches("find-next", state, goos) || target.ID == "panel-find-query" && m.uiKey(state, input.KeyEnter):
		t.find.advance(1)
	default:
		return false
	}
	return true
}

func (m *workspaceModel) renderPanelFind(view *htmlui.View) {
	t := m.panelFindTarget()
	setPanelVisible(view, "panel-find", t != nil)
	if t == nil {
		return
	}
	f := t.find
	view.Event("panel-find-query", htmlui.EventInput)
	view.Attr("panel-find-query", "value", f.query)
	view.Text("panel-find-count", f.label)
	view.Event("panel-find-close", htmlui.EventClick)
	for _, ref := range [...]string{"panel-find-previous", "panel-find-next"} {
		view.Event(ref, htmlui.EventClick)
		if len(f.matches) == 0 {
			view.Attr(ref, "disabled", "")
		} else {
			view.RemoveAttr(ref, "disabled")
		}
	}
}

func (t *extensionTerminal) closeFind() {
	t.find, t.restoreFocus = nil, true
}

func (t *extensionTerminal) search(query string) {
	f := t.find
	f.query, f.index, f.label = query, 0, ""
	f.pattern, _ = textsearch.Compile(query, textsearch.Options{})
	t.refreshSearch()
	f.reveal = len(f.matches) > 0
}

// A rolling log snapshot drops complete lines at the front. Keep the same
// occurrence and viewport when the retained suffix moves up.
func (t *extensionTerminal) shiftSearch(previous string, height float32) {
	end := strings.IndexByte(t.value, '\n')
	if end <= 0 {
		return
	}
	dropped := strings.Index(previous, t.value[:end+1])
	if dropped <= 0 || previous[dropped-1] != '\n' || !strings.HasPrefix(t.value, previous[dropped:]) {
		return
	}
	t.scrollY = max(0, t.scrollY-height*float32(strings.Count(previous[:dropped], "\n")))
	f := t.find
	removed := sort.Search(len(f.matches), func(i int) bool { return f.matches[i].Start >= dropped })
	if removed > 0 {
		f.reveal = f.index < removed
		f.index, f.label = max(0, f.index-removed), ""
	}
}

func (t *extensionTerminal) refreshSearch() {
	f := t.find
	previous := len(f.matches)
	if len(t.wraps) == 0 || f.query == "" {
		f.matches = f.pattern.FindAll(t.value, f.matches, pencodeFindMatchLimit)
	} else {
		t.searchWrapped()
	}
	if previous != len(f.matches) || f.label == "" {
		f.index = max(0, min(f.index, len(f.matches)-1))
		f.label = findCountLabel(f.index, len(f.matches), len(f.matches) == pencodeFindMatchLimit)
		f.reveal = (f.reveal || previous == 0) && len(f.matches) != 0
	}
}

func (t *extensionTerminal) searchWrapped() {
	f := t.find
	if len(f.joined) == 0 {
		f.joined = slices.Grow(f.joined[:0], len(t.value)-len(t.wraps))
		start := 0
		for _, br := range t.wraps {
			f.joined = append(f.joined, t.value[start:br.offset]...)
			start = br.offset + 1
		}
		f.joined = append(f.joined, t.value[start:]...)
	}
	f.matches = f.pattern.FindAll(f.joined, f.matches, pencodeFindMatchLimit)
	// Map the sorted, non-overlapping hits back to visual byte ranges. A
	// break at a match boundary belongs to neither adjacent highlight.
	j := 0
	for i := range f.matches {
		hit := &f.matches[i]
		for j < len(t.wraps) && t.wraps[j].offset <= hit.Start+j {
			j++
		}
		hit.Start += j
		for j < len(t.wraps) && t.wraps[j].offset < hit.End+j {
			j++
		}
		hit.End += j
	}
}

func (f *extensionTerminalFind) advance(step int) {
	if n := len(f.matches); n != 0 {
		f.index = (f.index + step + n) % n
		f.label = findCountLabel(f.index, n, n == pencodeFindMatchLimit)
		f.reveal = true
	}
}

func (t *extensionTerminal) syncFind(w *module.Content, m *workspaceModel, text *scene.Text2D, area *engineui.Textarea, viewport scene.TextRangeRect2D) bool {
	f := t.find
	if f.focus {
		if control, ok := w.HTMLControl(m.surface, "panel-find-query"); ok && w.Focus(control) {
			field := w.Mut[engineui.TextField](control)
			field.Anchor, field.Caret = 0, utf8.RuneCountInString(f.query)
			f.focus = false
		}
	}
	if !f.reveal || len(f.matches) == 0 {
		return false
	}
	match := f.matches[f.index]
	line := sort.Search(scene.TextLineCount2D(text), func(i int) bool {
		_, end, _, _ := scene.TextLineRange2D(text, i)
		return end > match.Start
	})
	start, end, rect, ok := scene.TextLineRange2D(text, line)
	if !ok {
		return false
	}
	x := float32(0)
	if rect.Width > viewport.Width {
		var widths [2]float32
		offsets := [...]int{match.Start - start, min(match.End, end) - start}
		if scene.MeasureTextLineOffsets2D(text, t.value[start:end], offsets[:], widths[:]) {
			x = max(0, (widths[0]+widths[1]-viewport.Width)/2)
		}
	}
	f.reveal, area.FollowTail, t.follow = false, false, false
	area.RestoreScroll(x, max(0, rect.Y+(rect.Height-viewport.Height)/2))
	return true
}

func (t *extensionTerminal) paintFind(w *module.Content, used *int, text *scene.Text2D, stack scene.UIStackIndex, transform scene.UITransform, first, end int) {
	f := t.find
	if len(f.matches) == 0 || t.theme == nil {
		return
	}
	start, _, _, _ := scene.TextLineRange2D(text, first)
	i := sort.Search(len(f.matches), func(i int) bool { return f.matches[i].End > start })
	for row := first; row < end && i < len(f.matches); row++ {
		left, right, rect, ok := scene.TextLineRange2D(text, row)
		if !ok || f.matches[i].Start >= right {
			continue
		}
		// Measure a visible line once even for dense, variable-width matches.
		base := i
		f.offsets = f.offsets[:0]
		for i < len(f.matches) && f.matches[i].Start < right {
			hit := f.matches[i]
			f.offsets = append(f.offsets, max(left, hit.Start)-left, min(right, hit.End)-left)
			if hit.End > right {
				break
			}
			i++
		}
		f.widths = slices.Grow(f.widths[:0], len(f.offsets))[:len(f.offsets)]
		if !scene.MeasureTextLineOffsets2D(text, t.value[left:right], f.offsets, f.widths) {
			continue
		}
		colors := t.theme.findColors
		for j := 0; j < len(f.widths); j += 2 {
			pos := scene.UITransformFromXY(transform.Translation.X.Value+rect.X+f.widths[j], transform.Translation.Y.Value+rect.Y)
			width := max(2, f.widths[j+1]-f.widths[j])
			active := base+j/2 == f.index
			fill := colors[0]
			if active {
				fill = colors[1]
			}
			t.terminalQuad(w, used, t.control, stack-1, pos, width, rect.Height, fill)
			if active {
				w.Mut[scene.Sprite2D](t.decorations[*used-1]).Shape = scene.OutlinedRoundedRectShape2D(fill, colors[2], 0, 1)
			}
		}
	}
}
