package workbench

import (
	"sort"
	"strconv"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/text"
	"github.com/onix-engine/onix/text/piecetree"
	engineui "github.com/onix-engine/onix/ui"
	"github.com/onix-engine/onix/ui/html"
)

type pencodeEditor struct {
	foldPreedit                         piecetree.Snapshot
	compositionFolds                    scene.TextLineLayout2D
	foldWorker                          *latestWorker[indentFoldJob, indentFoldResult]
	foldJob                             indentFoldJob
	foldIcons                           []ecs.Entity
	file                                *openFile
	compositionSource, compositionValue piecetree.Snapshot
	caretContent                        piecetree.Snapshot
	caretInfo                           string
	pagedEditorStyle, pagedGutterStyle  string
	compositionText                     string
	sourceLines                         []int
	numberBuffer                        []byte
	linkSpans                           []scene.TextSpan2D
	compositionSpans                    []scene.TextSpan2D
	git                                 *pencodeGitAnnotations
	navigationPaint                     pencodeNavigationPaint
	debugPaint                          pencodeDebugPaint
	layoutKey                           pencodeGutterLayoutKey
	brackets                            pencodeBracketIndex
	bracketBackground                   pencodeBracketBackground
	compositionPaint                    pencodeOverlayKey
	linkPaint                           pencodeOverlayKey
	diagnostics                         pencodeDiagnosticPaint
	findPaint                           pencodeFindPaint
	diagnosticLayout                    pencodeDiagnosticLayout
	compositionStart, compositionEnd    int
	firstLine, lastLine                 int
	control, text, gutter, numbers      ecs.Entity
	guide                               ecs.Entity
	caretIndex, caretLine               int
	caretPageLine, caretPageColumn      uint64
	pagedGutterWidth, pagedFontSize     int
	needsFocus                          bool
	restoreFocus                        bool
}

type pencodeGutterLayoutKey struct {
	lines               *scene.TextLineLayout2D
	font                *text.Font
	value               piecetree.Snapshot
	fontSize, dpi       float64
	wrapWidth, tabWidth float32
	foldRevision        uint64
	lineOffset          uint64
	wrapMode            scene.TextWrapMode
}

type pencodeEditorView struct {
	caret, anchor    int
	scrollX, scrollY float32
}

// Return focus after native input and layout settle, preserving the editor view.
func (model *workspaceModel) restoreEditorFocus(world *module.Content, state *input.State) {
	if !model.editor.restoreFocus {
		return
	}
	model.editor.restoreFocus = false
	if !model.languageEditorActive() {
		return
	}
	editor := model.languageEditor()
	field, ok := world.Get[engineui.TextField](editor.control)
	if ok && world.Focus(editor.control) {
		current := world.Mut[engineui.TextField](editor.control)
		current.Caret, current.Anchor = field.Caret, field.Anchor
		state.SetTextInputSelection(min(field.Caret, field.Anchor), max(field.Caret, field.Anchor))
		if textarea := world.Mut[engineui.Textarea](editor.control); textarea != nil {
			textarea.RestoreScroll(textarea.ScrollX, textarea.ScrollY)
		}
	}
}

// Snapshot after native input and layout, before a tab event can replace the
// shared control's value and clamp its selection to another document.
func (editor *pencodeEditor) saveView(world *module.Content, model *workspaceModel) {
	if editor.file == nil || editor.file != model.activeFile() || !model.textEditorActive() {
		return
	}
	field, ok := world.Get[engineui.TextField](editor.control)
	textarea, scrollOK := world.Get[engineui.Textarea](editor.control)
	if ok && scrollOK {
		editor.file.editorView = pencodeEditorView{field.Caret, field.Anchor, textarea.ScrollX, textarea.ScrollY}
		if model.findOpen && !model.findSelection && field.Focused && field.Caret != field.Anchor {
			model.captureFindScope(world)
		}
	}
}

const pencodeEditorWheelLines = 4

func (editor *pencodeEditor) sync(world *module.Content, surface ecs.Entity, model *workspaceModel) {
	editor.syncText(world, surface, model)
	editor.syncGutter(world, surface, model)
}

// Bind the code font before HTML and native layout measure the editor text.
func (editor *pencodeEditor) syncText(world *module.Content, surface ecs.Entity, model *workspaceModel) {
	model.focusCloseDialog(world, surface)
	file := model.activeFile()
	visible := model.screen == pencodeWorkspace && file != nil && model.textEditorActive()
	for _, entity := range [...]ecs.Entity{editor.gutter, editor.numbers} {
		world.SetIfChanged(entity, scene.Visibility{Visible: visible})
	}
	if !visible {
		editor.file = nil
		editor.needsFocus = false
		world.SetIfChanged(editor.guide, scene.Visibility{})
		model.focusFindInput(world, surface)
		editor.syncCaretStatus(world, surface, model)
		return
	}
	if !world.IsAlive(editor.control) {
		editor.control, editor.text = 0, 0
		editor.control, _ = world.HTMLControl(surface, "editor")
		if editor.control != 0 {
			_ = world.Insert(editor.control, engineui.TextFieldKeyHandler{Handle: model.editorKeyHandled})
		}
	}
	if !world.IsAlive(editor.text) {
		editor.text, _ = world.FindPart[engineui.ValuePart, scene.Text2D](editor.control)
	}
	if control := world.Mut[html.Control](editor.control); control != nil {
		control.ReadOnly = file.pageLoading
	}
	valueText := model.bindCodeText(world, editor.control, editor.text, file)
	if valueText == nil {
		return
	}
	guideColor := graphics.ColorRGBA{}
	if model.workbenchTheme != nil {
		guideColor = model.workbenchTheme.guide
	}
	editor.syncWidthGuide(world, model.settings.EditorWidth, guideColor)
	field, _ := world.Get[engineui.TextField](editor.control)
	if content := model.activeSnapshot(); field.Buffer != &file.buffer || content != field.Text() {
		model.bindEditorSnapshot(world, content)
	}
	model.focusFindInput(world, surface)
	if editor.file != file || editor.needsFocus {
		editor.needsFocus = false
		if !model.folderSearch.open && !model.quickOpen && !model.findOpen && !model.settingsOpen && model.closing.action == pencodeCloseNone {
			// A comparison tab can still hide this control until HTML reconciles.
			// Retry on the next frame once the file editor is interactive again.
			editor.needsFocus = !world.Focus(editor.control)
			if editor.needsFocus && model.app != nil {
				model.app.RequestRender()
			}
		}
		// Focus can move the caret to the end; restore the document after it.
		if field := world.Mut[engineui.TextField](editor.control); field != nil {
			length := file.snapshotBuffer().Runes()
			field.Caret, field.Anchor = min(file.editorView.caret, length), min(file.editorView.anchor, length)
			field.ScrollX = 0
			field.Composition = ""
			field.Selecting = false
		}
		if textarea := world.Mut[engineui.Textarea](editor.control); textarea != nil {
			textarea.RestoreScroll(file.editorView.scrollX, file.editorView.scrollY)
		}
		if link, ok := world.Get[html.ControlText](editor.text); ok {
			transform := world.Mut[scene.UITransform](editor.text)
			transform.Translation.X.Value, transform.Translation.Y.Value = link.Content.X-file.editorView.scrollX, link.Content.Y-file.editorView.scrollY
		}
		editor.file = file
	}
	if field := world.Mut[engineui.TextField](editor.control); field != nil {
		field.Buffer = file.snapshotBuffer()
		field.Source = file.snapshot()
		field.Value = ""
	}
	field, _ = world.Get[engineui.TextField](editor.control)
	editor.syncHighlight(valueText, field, model)
	editor.syncFolds(model, valueText, file, field.Caret, field.Anchor, field.Composition != "")
	editor.syncDiagnosticLayout(world, model, valueText)
	editor.syncCaretStatus(world, surface, model)
}

func (model *workspaceModel) bindCodeText(world *module.Content, control, entity ecs.Entity, file *openFile) *scene.Text2D {
	if model.workbenchTheme != nil && control != 0 {
		model.workbenchTheme.editorColors.apply(world, control)
	}
	font := model.codeFont()
	if binding := world.Mut[html.ControlTextFont](control); binding != nil {
		binding.Font = font
	} else {
		_ = world.Insert(control, html.ControlTextFont{Font: font})
	}
	valueText := world.Mut[scene.Text2D](entity)
	if valueText == nil {
		return nil
	}
	valueText.Index = file.snapshotBuffer()
	if font != nil {
		valueText.Font = font
	}
	if width, ok := world.ControlTextTabWidth(control, valueText); ok {
		valueText.TabWidth = width
	}
	if textarea := world.Mut[engineui.Textarea](control); textarea != nil {
		textarea.CaptureTab = true
		textarea.WheelStep = valueText.LineHeight * pencodeEditorWheelLines
		textarea.WrapTokens = true
		textarea.SelectTokens = true
		textarea.WrapWidthPercent = float32(model.settings.EditorWidth)
		if link, ok := world.Get[html.ControlText](entity); ok {
			valueText.WrapMode = scene.TextWrapTokens
			valueText.WrapWidth = link.Content.Width * textarea.WrapWidthPercent / 100
		}
	}
	return valueText
}

func (m *workspaceModel) renderStatusDetails(view *html.View) {
	setPanelVisible(view, "status-details", m.textEditorActive())
	setPanelVisible(view, "line-info", m.lineInfo != "")
	view.Text("line-info", m.lineInfo)
}

func (editor *pencodeEditor) syncCaretStatus(world *module.Content, surface ecs.Entity, model *workspaceModel) {
	field, ok := world.Get[engineui.TextField](editor.control)
	visible := ok && model.screen == pencodeWorkspace && model.textEditorActive()
	if !visible && editor.caretLine == 0 {
		return
	}
	node, ok := world.HTMLNode(surface, "caret-info")
	if !ok {
		return
	}
	label := ""
	if visible {
		file := model.activeFile()
		if editor.caretLine != 0 && editor.caretContent == field.Text() && editor.caretIndex == field.Caret &&
			editor.caretPageLine == file.page.Line && editor.caretPageColumn == file.page.Column {
			return
		}
		document := file.snapshotBuffer()
		line, column := document.Position(document.ByteOffset(field.Caret))
		fileColumn := uint64(column) + 1
		if line == 0 {
			fileColumn += file.page.Column
		}
		var buffer [64]byte
		value := append(buffer[:0], "Ln "...)
		value = strconv.AppendUint(value, file.page.Line+uint64(line)+1, 10)
		value = append(value, ", Col "...)
		value = strconv.AppendUint(value, fileColumn, 10)
		label = string(value)
		editor.caretContent, editor.caretIndex, editor.caretLine = field.Text(), field.Caret, line+1
		editor.caretPageLine, editor.caretPageColumn = file.page.Line, file.page.Column
	} else {
		editor.caretContent, editor.caretIndex, editor.caretLine = piecetree.Snapshot{}, 0, 0
	}
	// Update only the status text; caret movement must not rebuild the file tree.
	editor.caretInfo = label
	node.SetText(label)
	if model.app != nil {
		model.app.RequestRender()
	}
}

func (editor *pencodeEditor) syncHighlight(valueText *scene.Text2D, field engineui.TextField, model *workspaceModel) {
	var spans []scene.TextSpan2D
	if model.highlightedContent == field.Text() {
		spans = model.highlightScratch
	}
	if file := model.activeFile(); file != nil && file.snapshot() == field.Text() {
		spans = model.languageHighlight(spans)
	}
	spans = editor.languageLinkSpans(model, field, spans, model.activeFile(), model.highlightPaintRevision)
	spans = editor.brackets.highlight(field, model, spans)
	key := pencodeOverlayPaintKey(model, field.Text(), spans, editor.brackets.match[0], editor.brackets.match[1])
	spans, key = editor.diagnostics.fadeUnused(model, valueText.Color, spans, key)
	editor.syncPaint(valueText, field, spans, key)
}

func (editor *pencodeEditor) languageLinkSpans(model *workspaceModel, field engineui.TextField, spans []scene.TextSpan2D, file *openFile, revision uint64) []scene.TextSpan2D {
	if field.Composition == "" {
		hover := &model.languageUI.hover
		if hover.link && file != nil && hover.file == file && hover.content == field.Text() && hover.start >= 0 && hover.start < hover.end && hover.end <= field.Text().Len() && model.workbenchTheme != nil {
			link := [...]scene.TextSpan2D{{Start: hover.start, End: hover.end, Color: model.workbenchTheme.link}}
			key := pencodeOverlayPaintKey(model, field.Text(), spans, hover.start, hover.end)
			key.paint = revision
			if key != editor.linkPaint {
				editor.linkSpans = overlayLanguageSpans(editor.linkSpans[:0], spans, link[:])
				editor.linkPaint = key
			}
			spans = editor.linkSpans
		}
	}
	return spans
}

func (editor *pencodeEditor) syncPaint(valueText *scene.Text2D, field engineui.TextField, spans []scene.TextSpan2D, paint pencodeOverlayKey) {
	source := field.Text()
	if field.Composition == "" {
		valueText.Value, valueText.Spans = source, spans
		editor.compositionSource, editor.compositionValue = piecetree.Snapshot{}, piecetree.Snapshot{}
		editor.compositionText = ""
		editor.compositionPaint = pencodeOverlayKey{}
		return
	}
	// Check rune positions before scanning a flat snapshot for byte offsets.
	start, end := min(field.Caret, field.Anchor), max(field.Caret, field.Anchor)
	changed := editor.compositionSource != source || editor.compositionText != field.Composition ||
		editor.compositionStart != start || editor.compositionEnd != end
	if changed || editor.compositionPaint != paint {
		prefix, oldEnd := pencodeSelectionBytes(source, start, end)
		if changed {
			editor.compositionValue = source.Replace(prefix, oldEnd, field.Composition)
			editor.compositionSource, editor.compositionText = source, field.Composition
			editor.compositionStart, editor.compositionEnd = start, end
		}
		editor.compositionSpans = rebasePencodeSpans(editor.compositionSpans[:0], spans, prefix, oldEnd, prefix+len(field.Composition))
		editor.compositionPaint = paint
	}
	valueText.Value, valueText.Spans = editor.compositionValue, editor.compositionSpans
}

func (editor *pencodeEditor) syncGutter(world *module.Content, surface ecs.Entity, model *workspaceModel) {
	visible := model.screen == pencodeWorkspace && model.textEditorActive()
	width := 0
	if visible {
		width = model.gitAnnotationWidth()
	}
	model.updateGitAnnotations(width)
	if width == 0 && editor.git != nil {
		editor.git.paint.hide(world)
	}
	if !visible {
		return
	}
	valueText := world.Mut[scene.Text2D](editor.text)
	if valueText == nil {
		return
	}
	if width > 0 && editor.git.fitWidth(valueText, max(200, 16+14*model.settings.FontSize)) {
		model.refreshRegion(world, pencodeRefreshEditor)
	}
	valueTransform, _ := world.Get[scene.UITransform](editor.text)
	if !world.IsAlive(editor.gutter) {
		bundle := ecs.NewBundle(6)
		bundle.Put(scene.UITransformFromXY(0, 0))
		bundle.Put(scene.UIGlobalTransform{})
		bundle.Put(scene.Parent{Entity: surface})
		bundle.Put(scene.ClipRect2D{})
		bundle.Put(scene.Visibility{})
		editor.gutter = world.Spawn(bundle)
		bundle = ecs.NewBundle(7)
		bundle.Put(scene.UITransformFromXY(14, 0))
		bundle.Put(scene.UIGlobalTransform{})
		bundle.Put(scene.Parent{Entity: editor.gutter})
		bundle.Put(scene.AnchorTopLeft)
		bundle.Put(scene.Visibility{Visible: true})
		bundle.Put(scene.NewText2D(""))
		stack, _ := world.Get[scene.UIStackIndex](editor.text)
		bundle.Put(stack)
		editor.numbers = world.Spawn(bundle)
		editor.layoutKey = pencodeGutterLayoutKey{}
	}
	stack, _ := world.Get[scene.UIStackIndex](editor.text)
	world.SetIfChanged(editor.numbers, stack)
	visibility := world.Mut[scene.Visibility](editor.gutter)
	visibility.Visible = visible
	gutterNode, ok := world.HTMLNode(surface, "editor-gutter")
	if !ok {
		return
	}
	bounds, ok := gutterNode.Bounds()
	if !ok {
		return
	}
	transform := world.Mut[scene.UITransform](editor.gutter)
	transform.Translation.X.Value, transform.Translation.Y.Value = float32(bounds.X), float32(bounds.Y)
	clip := world.Mut[scene.ClipRect2D](editor.gutter)
	clip.Width, clip.Height = float32(bounds.Width), float32(bounds.Height)
	numbers := world.Mut[scene.Text2D](editor.numbers)
	numbers.Font, numbers.FontSize, numbers.DPI = valueText.Font, valueText.FontSize, valueText.DPI
	numbers.LineHeight = valueText.LineHeight
	// Share the font's centered line metrics with code and diagnostic labels.
	numbers.InkOffsetY = valueText.InkOffsetY
	model.ensureSyntaxTheme()
	numbers.Color = pencodeSyntaxColor(themeForeground(model.syntaxTheme, model.syntaxTheme.Colors.EditorLineNumberForeground))
	bounds.Width -= float32(width)
	numbers.TextAlignment, numbers.WrapWidth = scene.TextAlignRight, float32(bounds.Width)-23-foldIconSize
	lineHeight := numbers.LineHeight
	if lineHeight <= 0 {
		return
	}
	// Use the value visual's origin, including the textarea's native scroll.
	originY := valueTransform.Translation.Y.Value
	count := scene.TextLineCount2D(valueText)
	first := editorFirstLineAfter(valueText, count, -originY)
	last := first + sort.Search(count-first, func(index int) bool {
		_, _, rect, _ := scene.TextLineRange2D(valueText, first+index)
		return originY+rect.Y >= bounds.Height
	})
	key := gutterLayoutKey(valueText)
	file := model.activeFile()
	key.lineOffset = file.page.Line
	_, _, firstRow, _ := scene.TextLineRange2D(valueText, first)
	layoutChanged := key != editor.layoutKey || first != editor.firstLine || last != editor.lastLine
	if layoutChanged {
		editor.sourceLines = editor.sourceLines[:0]
		buffer := editor.numberBuffer[:0]
		previousY := firstRow.Y
		document := file.snapshotBuffer()
		value := valueText.Value
		indexed := document.MatchesSnapshot(value)
		for index := first; index < last; index++ {
			start, _, row, _ := scene.TextLineRange2D(valueText, index)
			for range int((row.Y-previousY)/lineHeight + .5) {
				buffer = append(buffer, '\n')
			}
			previousY = row.Y
			number := 0
			if index == 0 || start > 0 && value.ByteAt(start-1) == '\n' {
				line := 0
				if indexed {
					line, _ = document.Position(start)
				} else {
					line, _ = value.Position(start)
				}
				number = line + 1
				buffer = strconv.AppendUint(buffer, key.lineOffset+uint64(number), 10)
			}
			editor.sourceLines = append(editor.sourceLines, number)
		}
		editor.numberBuffer = buffer
		if string(buffer) != numbers.Value.String() {
			numbers.SetValue(string(buffer))
		}
		editor.layoutKey = key
	}
	editor.firstLine, editor.lastLine = first, last
	numberTransform := world.Mut[scene.UITransform](editor.numbers)
	numberTransform.Translation.Y.Value = originY + firstRow.Y
	if width != 0 {
		editor.git.paint.sync(world, model, valueText, stack, bounds.Width, float32(width), bounds.Height, originY+firstRow.Y, firstRow.Y, layoutChanged)
	}
	editor.paintFoldIcons(world, model, valueText, bounds, originY, lineHeight, stack)
}

func editorFirstLineAfter(text *scene.Text2D, count int, y float32) int {
	return sort.Search(count, func(line int) bool {
		_, _, rect, _ := scene.TextLineRange2D(text, line)
		return rect.Y+rect.Height > y
	})
}

func editorLineAtY(text *scene.Text2D, y float32) int {
	line := editorFirstLineAfter(text, scene.TextLineCount2D(text), y)
	if _, _, rect, ok := scene.TextLineRange2D(text, line); ok && y >= rect.Y {
		return line
	}
	return -1
}

// Parent changes go through the module's reparent operation. Avoid queuing a
// structural change while the HTML control is still the same.
func setVisualParent(world *module.Content, entity, parent ecs.Entity) bool {
	current, _ := world.Get[scene.Parent](entity)
	return current.Entity != parent && world.Insert(entity, scene.Parent{Entity: parent}) == nil
}

func (editor *pencodeEditor) syncWidthGuide(world *module.Content, widthPercent int, color graphics.ColorRGBA) {
	link, ok := world.Get[html.ControlText](editor.text)
	if !ok {
		return
	}
	size, _ := world.Get[scene.Size2D](editor.control)
	stack, _ := world.Get[scene.UIStackIndex](editor.control)
	width := link.Content.Width * float32(widthPercent) / 100
	visibility := scene.Visibility{Visible: width > 0 && width < link.Content.Width}
	guideSize := scene.Size2D{Width: 1, Height: size.Height}
	if !world.IsAlive(editor.guide) {
		bundle := ecs.NewBundle(8)
		transform := scene.UITransformFromXY(link.Content.X+width, 0)
		bundle.Put(transform)
		bundle.Put(scene.UIGlobalTransform{})
		bundle.Put(scene.Parent{Entity: editor.control})
		bundle.Put(scene.AnchorTopLeft)
		bundle.Put(visibility)
		bundle.Put(guideSize)
		sprite := scene.NewSprite2D()
		sprite.Shape = scene.RoundedRectShape2D(color, 0)
		sprite.Width, sprite.Height = 1, size.Height
		bundle.Put(sprite)
		bundle.Put(stack)
		editor.guide = world.Spawn(bundle)
		return
	}
	world.SetIfChanged(editor.guide, stack)
	setVisualParent(world, editor.guide, editor.control)
	world.SetIfChanged(editor.guide, visibility)
	world.SetIfChanged(editor.guide, guideSize)
	transform := world.Mut[scene.UITransform](editor.guide)
	transform.Translation.X.Value = link.Content.X + width
	sprite := world.Mut[scene.Sprite2D](editor.guide)
	sprite.Shape.Fill = color
	sprite.Width, sprite.Height = 1, size.Height
}

func (editor *pencodeEditor) dispose(world *module.Content) {
	if editor.git != nil {
		editor.git.stop()
		editor.git.worker.close()
		editor.git.paint.dispose(world)
	}
	if editor.foldWorker != nil {
		editor.foldWorker.close()
	}
	for _, icon := range editor.foldIcons {
		world.Despawn(icon)
	}
	editor.debugPaint.dispose(world)
	editor.diagnostics.dispose(world)
	editor.findPaint.dispose(world)
	world.Despawn(editor.bracketBackground.entity)
	world.Despawn(editor.navigationPaint.background)
	world.Despawn(editor.numbers)
	world.Despawn(editor.gutter)
	world.Despawn(editor.guide)
	*editor = pencodeEditor{}
}
