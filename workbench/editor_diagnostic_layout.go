package workbench

import (
	"cmp"
	"slices"
	"sort"

	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

type pencodeDiagnosticLayout struct {
	base    *scene.TextLineLayout2D
	labels  []pencodeDiagnosticLabel
	lines   scene.TextLineLayout2D
	key     pencodeDiagnosticLayoutKey
	measure scene.Text2D
}

type pencodeDiagnosticLayoutKey struct {
	file                      *openFile
	source                    pencodeGutterLayoutKey
	revision                  uint64
	x, width, spacing, height float32
}

type pencodeDiagnosticLabel struct {
	line, diagnostic    int
	x, y, width, height float32
	wrap                scene.TextWrapMode
}

// Layout messages after the final visual row of their source line. Extra rows
// are gaps in the native text layout, so they participate in editor scrolling.
func (editor *pencodeEditor) syncDiagnosticLayout(world *module.Content, model *workspaceModel, text *scene.Text2D) bool {
	layout, paint := &editor.diagnosticLayout, &editor.diagnostics
	if text == nil {
		return false
	}
	wasSpaced := text.LineLayout == &layout.lines
	if !wasSpaced {
		layout.base = text.LineLayout
	}
	file := model.activeFile()
	link, _ := world.Get[htmlui.ControlText](editor.text)
	key := pencodeDiagnosticLayoutKey{}
	if model.screen == pencodeWorkspace && !model.settingsOpen && model.textEditorActive() && file != nil &&
		text.Value == file.snapshot() && text.LineHeight > 0 && link.Content.Width > 0 && model.workbenchTheme != nil {
		paint.syncRanges(model, file)
		if len(paint.ranges) > 0 {
			key = pencodeDiagnosticLayoutKey{
				file: file, source: gutterLayoutKeyFor(text, layout.base), revision: paint.revision,
				x: link.Content.X, width: link.Content.Width, spacing: text.LetterSpacing, height: text.LineHeight,
			}
		}
	}
	changed := layout.key != key
	if changed {
		text.LineLayout = layout.base
		layout.key = key
		layout.labels = layout.labels[:0]
		layout.lines.Offsets = layout.lines.Offsets[:0]
		layout.lines.Hidden = nil
		layout.lines.Height = 0
		layout.lines.Revision++
		if key.file != nil {
			layout.reflow(text, file, paint.ranges)
		}
	}
	spaced := len(layout.lines.Offsets) > 0 || layout.lines.Height > 0
	if spaced {
		text.LineLayout = &layout.lines
	}
	return wasSpaced != spaced || spaced && changed
}

func (layout *pencodeDiagnosticLayout) reflow(text *scene.Text2D, file *openFile, diagnostics []pencodeDiagnosticRange) {
	count := scene.TextLineCount2D(text)
	if count == 0 {
		return
	}
	buffer := file.snapshotBuffer()
	for i, diagnostic := range diagnostics {
		if diagnostic.message == "" {
			continue
		}
		sourceLine, _ := buffer.Position(diagnostic.start)
		start, end := buffer.LineStart(sourceLine), buffer.Len()
		if sourceLine+1 < buffer.Lines() {
			end = buffer.LineStart(sourceLine+1) - 1
		}
		line := sort.Search(count, func(line int) bool {
			lineStart, _, _, _ := scene.TextLineRange2D(text, line)
			return lineStart > end
		}) - 1
		lineStart, _, _, ok := scene.TextLineRange2D(text, line)
		if ok && lineStart >= start {
			layout.labels = append(layout.labels, pencodeDiagnosticLabel{line: line, diagnostic: i})
		}
	}
	// Diagnostic ranges are sorted by descending severity number. Prefer the
	// lowest severity number and keep the existing order on ties.
	slices.SortFunc(layout.labels, func(a, b pencodeDiagnosticLabel) int {
		if a.line != b.line {
			return cmp.Compare(a.line, b.line)
		}
		if severity := cmp.Compare(diagnostics[a.diagnostic].severity, diagnostics[b.diagnostic].severity); severity != 0 {
			return severity
		}
		return cmp.Compare(a.diagnostic, b.diagnostic)
	})
	var shift float32
	labels := layout.labels[:0]
	for _, label := range layout.labels {
		if len(labels) > 0 && labels[len(labels)-1].line == label.line {
			continue
		}
		_, _, row, _ := scene.TextLineRange2D(text, label.line)
		label.x = layout.key.x + row.X + row.Width + float32(text.FontSize)*2
		label.y, label.height = row.Y+shift, row.Height
		message := diagnostics[label.diagnostic].message
		offsets := [1]int{len(message)}
		var widths [1]float32
		scene.MeasureTextLineOffsets2D(text, message, offsets[:], widths[:])
		width := widths[0]
		label.wrap = scene.TextWrapNone
		if label.x+width > layout.key.x+layout.key.width {
			label.x, label.y, label.width = layout.key.x, label.y+row.Height, layout.key.width
			label.wrap = scene.TextWrapWords
			if width > label.width {
				measure := &layout.measure
				setDiagnosticText(measure, text, message, label.width, label.wrap)
				if minimum, _ := scene.MeasureTextMinimumWidth2D(measure); minimum > label.width {
					label.wrap = scene.TextWrapCharacters
					measure.WrapMode = label.wrap
				}
				label.height = float32(scene.TextLineCount2D(measure)) * row.Height
			}
			shift += label.height
			if next := label.line + 1; next < count {
				offsets := layout.lines.Offsets
				layout.lines.Offsets = slices.Grow(offsets, next+1-len(offsets))[:next+1]
				clear(layout.lines.Offsets[len(offsets):next])
				_, _, nextRow, _ := scene.TextLineRange2D(text, next)
				layout.lines.Offsets[next] = nextRow.Y + shift
			} else {
				layout.lines.Height = label.y + label.height
			}
		}
		labels = append(labels, label)
	}
	layout.labels = labels
	if layout.base != nil {
		layout.lines.Hidden = layout.base.Hidden
	}
}

func setDiagnosticText(text, source *scene.Text2D, message string, width float32, wrap scene.TextWrapMode) {
	text.SetValue(message)
	text.Font, text.FontSize, text.DPI = source.Font, source.FontSize, source.DPI
	text.LineHeight, text.InkOffsetY, text.LetterSpacing, text.TabWidth = source.LineHeight, source.InkOffsetY, source.LetterSpacing, source.TabWidth
	text.WrapMode, text.WrapWidth = wrap, width
}
