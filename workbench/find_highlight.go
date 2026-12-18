package workbench

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	"github.com/pencode-labs/pencode/textsearch"
)

type pencodeFindPaint struct {
	theme       *pencodeTheme
	occurrences []textsearch.Match
	pencodeDiagnosticPaint
	selection   [2]int
	index       int
	viewportTop float32
}

func (paint *pencodeFindPaint) sync(world *module.Content, m *workspaceModel) {
	var selection [2]int
	if !m.findOpen {
		field := world.Ref[engineui.TextField](m.editor.control)
		if field == nil || !field.Focused || field.Selecting || field.Composition != "" || field.Anchor >= field.Caret || field.Text() != m.activeSnapshot() {
			paint.hide(world)
			return
		}
		selection = [2]int{field.Anchor, field.Caret}
		// Native double-click selection is complete on mouse down. Ignore
		// selections created by dragging, navigation or closing the find bar.
		if paint.key.file != m.activeFile() || paint.key.layout.value != field.Text() || paint.selection != selection {
			state, _ := world.Resource[*input.State]()
			if !state.MousePressed(input.MouseLeft) {
				paint.hide(world)
				return
			}
		}
	}
	if m.screen != pencodeWorkspace || !m.textEditorActive() || m.renderedFind() != nil {
		paint.hide(world)
		return
	}
	if m.findOpen {
		m.refreshFindMatches()
	}
	if paint.selection != selection {
		paint.hide(world)
		paint.selection = selection
	}
	paint.syncEditor(world, m, &m.editor, m.activeFile(), m.findMatches, m.findIndex, nil)
}

func (paint *pencodeFindPaint) syncEditor(world *module.Content, m *workspaceModel, editor *pencodeEditor, file *openFile, matches []textsearch.Match, index int, scroll *scene.UIScroll) {
	text := world.Mut[scene.Text2D](editor.text)
	if m.findOpen && len(matches) == 0 || m.settingsOpen || m.workbenchTheme == nil || text == nil || text.Value != file.snapshot() {
		paint.hide(world)
		return
	}
	transform, _ := world.Get[scene.UITransform](editor.text)
	size, _ := world.Get[scene.Size2D](editor.control)
	top, height := float32(0), size.Height
	if scroll != nil {
		top, height = -scroll.Position[1], scroll.ViewportSize[1]
	}
	stack, _ := world.Get[scene.UIStackIndex](editor.text)
	colors := m.workbenchTheme.findColors
	if !m.findOpen {
		colors[0] = m.workbenchTheme.matchBackground
	}
	key := pencodeDiagnosticPaintKey{
		layout: gutterLayoutKey(text),
		file:   file, revision: m.findRevision, x: transform.Translation.X.Value, y: transform.Translation.Y.Value,
		width: size.Width, height: height, spacing: text.LetterSpacing, lineHeight: text.LineHeight, ink: text.InkOffsetY, stack: stack, color: colors[0],
	}
	parent, _ := world.Get[scene.Parent](paint.root)
	if key == paint.key && paint.index == index && paint.viewportTop == top && paint.theme == m.workbenchTheme && parent.Entity == editor.control {
		return
	}
	if text.LineHeight <= 0 {
		return
	}
	if !m.findOpen {
		paint.occurrences = selectionOccurrences(paint.occurrences[:0], text, editor, file, paint.selection)
		matches = paint.occurrences
	}
	if !world.IsAlive(paint.root) {
		paint.dispose(world)
		bundle := ecs.NewBundle(7)
		bundle.Put(scene.UITransformFromXY(0, 0))
		bundle.Put(scene.UIGlobalTransform{})
		bundle.Put(scene.Parent{Entity: editor.control})
		bundle.Put(scene.AnchorTopLeft)
		bundle.Put(scene.Visibility{})
		bundle.Put(scene.ClipRect2D{})
		bundle.Put(scene.Size2D{})
		paint.root = world.Spawn(bundle)
	} else if parent.Entity != editor.control {
		// HTML can remount the textarea while the find bar remains open.
		if err := world.Insert(paint.root, scene.Parent{Entity: editor.control}); err != nil {
			return
		}
	}
	world.SetIfChanged(paint.root, scene.Visibility{Visible: true})
	world.SetIfChanged(paint.root, scene.ClipRect2D{Width: size.Width, Height: size.Height})
	world.SetIfChanged(paint.root, size)
	used := 0
	count := scene.TextLineCount2D(text)
	first := editorFirstLineAfter(text, count, top-key.y)
	for line := first; line < count; line++ {
		start, end, rect, _ := scene.TextLineRange2D(text, line)
		y := key.y + rect.Y
		if y >= top+height {
			break
		}
		matchIndex := sort.Search(len(matches), func(i int) bool { return matches[i].End >= start })
		for i := matchIndex; i < len(matches) && matches[i].Start <= end; i++ {
			match := matches[i]
			left, right := max(start, match.Start), min(end, match.End)
			if left >= right && match.Start != match.End {
				continue
			}
			var bounds scene.TextRangeRect2D
			if left < right {
				paint.underlines, bounds, _ = scene.AppendTextUnderlineRects2D(paint.underlines[:0], text, line, left, right, 1)
			} else {
				// Zero-width regex matches still need a visible marker.
				x, _, _, _, ok := scene.TextCaretRect2D(text, text.Value, file.snapshotBuffer().RuneOffset(left))
				if !ok {
					continue
				}
				bounds.X, bounds.Width = x, 2
			}
			x, width := key.x+bounds.X, max(2, bounds.Width)
			if !m.findOpen {
				paint.matchBox(world, &used, stack-1, x, y, width, rect.Height, colors[0], m.workbenchTheme.matchBorder)
				continue
			}
			fill := colors[0]
			if i == index {
				fill = colors[1]
			}
			paint.quad(world, &used, stack-1, x, y, width, rect.Height, 0, fill)
			if i == index {
				// Keep the outline above native selection without tinting the code.
				paint.matchBox(world, &used, stack+1, x, y, width, rect.Height, graphics.ColorRGBA{}, colors[2])
			}
		}
	}
	for _, entity := range paint.quads[used:] {
		world.SetIfChanged(entity, scene.Visibility{})
	}
	paint.key, paint.index, paint.theme, paint.viewportTop = key, index, m.workbenchTheme, top
}

func (paint *pencodeFindPaint) matchBox(world *module.Content, used *int, stack scene.UIStackIndex, x, y, width, height float32, fill, border graphics.ColorRGBA) {
	entity := pencodeDiagnosticEntity(&paint.pencodeDiagnosticPaint, world, &paint.quads, used, stack, scene.NewSprite2D())
	world.SetIfChanged(entity, scene.UITransformFromXY(x, y))
	world.SetIfChanged(entity, scene.Size2D{Width: width, Height: height})
	sprite := scene.NewSprite2D()
	sprite.Width, sprite.Height = width, height
	sprite.Shape = scene.OutlinedRoundedRectShape2D(fill, border, 0, 1)
	world.SetIfChanged(entity, sprite)
}

// Search only visible rows, allowing matches across soft wraps. The native
// selection remains the sole target of typing and clipboard operations.
func selectionOccurrences(dst []textsearch.Match, text *scene.Text2D, editor *pencodeEditor, file *openFile, selection [2]int) []textsearch.Match {
	buffer := file.snapshotBuffer()
	left, right := buffer.ByteOffset(selection[0]), buffer.ByteOffset(selection[1])
	value := text.Value
	if left >= right || editor.firstLine >= editor.lastLine {
		return dst
	}
	line, _ := buffer.Position(left)
	if right > buffer.LineStart(line+1) {
		return dst
	}
	query := value.Slice(left, right)
	if strings.TrimSpace(query) == "" || strings.ContainsAny(query, "\r\n") {
		return dst
	}
	// A PHP variable can also occur in a method name, e.g. $count and getCount.
	variable := len(query) > 1 && query[0] == '$'
	if variable {
		query = query[1:]
	}
	start, _, _, _ := scene.TextLineRange2D(text, editor.firstLine)
	_, end, _, _ := scene.TextLineRange2D(text, editor.lastLine-1)
	padding := utf8.UTFMax * (selection[1] - selection[0])
	if start > 0 && value.ByteAt(start-1) != '\n' {
		start = max(0, start-padding)
	}
	if end < value.Len() && value.ByteAt(end) != '\n' {
		end = min(value.Len(), end+padding)
	}
	var hidden []scene.TextHiddenLines2D
	if layout := text.LineLayout; layout != nil {
		hidden = layout.Hidden
		hidden = hidden[sort.Search(len(hidden), func(i int) bool { return hidden[i].End > start }):]
	}
	for start < end {
		limit := end
		if len(hidden) != 0 {
			limit = min(end, hidden[0].Start)
		}
		first, last := textsearch.IndexFoldSnapshot(value, query, start, limit)
		if first < 0 {
			if limit == end {
				break
			}
			start, hidden = hidden[0].End, hidden[1:]
			continue
		}
		start = last
		if variable && first > 0 && value.ByteAt(first-1) == '$' {
			first--
		}
		if last <= left || first >= right {
			dst = append(dst, textsearch.Match{Start: first, End: last})
		}
	}
	return dst
}
