package workbench

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/syntax"
	"github.com/onix-engine/onix/text/piecetree"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/lsp"
)

const (
	pencodeCompletionDelay = 120 * time.Millisecond
	pencodeHoverDelay      = 350 * time.Millisecond
)

type pencodeLanguageInteraction struct {
	completionDue                             time.Time
	completionFile                            *openFile
	contextFile                               *openFile
	completionContent                         piecetree.Snapshot
	contextContent                            piecetree.Snapshot
	completionMethod, trigger                 string
	underlineRects                            []scene.TextRangeRect2D
	underlineNodes                            []htmlui.VNode
	hover                                     pencodeLanguageHover
	contextGroup, contextSubIndex             int
	completionCaret                           int
	contextCaret, contextAnchor, contextIndex int
	contextX, contextY                        float32
	underlineOriginX, underlineOriginY        float32
	contextSubX, contextSubY                  float32
	contextPointerX, contextPointerY          float32
	contextOpen                               bool
	contextFocus                              bool
	contextGutter                             bool
	keysHandled                               bool
}

type pencodeLanguageHover struct {
	due                time.Time
	definitions        *syntax.Definitions
	cancel             context.CancelFunc
	file               *openFile
	theme              *syntax.Theme
	content            piecetree.Snapshot
	body               string
	result             json.RawMessage
	nodes              []htmlui.VNode
	offset, start, end int // UTF-8 byte offsets, including the request position.
	token              uint64
	underline          htmlui.Rect
	viewport           htmlui.Rect
	x, y               float32
	pointerX, pointerY float32 // Mouse anchor relative to editor-body, before viewport clamping.
	open, link         bool
	positioned         bool
}

func (model *workspaceModel) wakeLanguageAt(due time.Time) {
	if !due.IsZero() && model.app != nil && model.app.WakeAt != nil {
		model.app.WakeAt(due)
	}
}

func (model *workspaceModel) languageProvider(doc *pencodeLanguageDocument, method string) *pencodeLanguageSession {
	if doc == nil || model.languages == nil {
		return nil
	}
	if !doc.writable() {
		switch method {
		case "textDocument/completion", "textDocument/rename", "textDocument/formatting", "textDocument/rangeFormatting", "textDocument/codeAction", "textDocument/codeLens":
			return nil
		}
	}
	capability, _ := languageAction(method)
	for _, server := range model.languages.servers {
		candidate := model.languages.sessions[pencodeLanguageKey{doc.root, server.ID, doc.pane}]
		if synced, ok := doc.servers[candidate]; ok && candidate != nil && candidate.client != nil && !candidate.failed && synced.version == doc.version && candidate.client.Supports(method, capability) {
			return candidate
		}
	}
	return nil
}

// Only native typing/retriggering opens suggestions; paste, undo and IME preedit
// must not dispatch requests for intermediate documents.
func (model *workspaceModel) scheduleLanguageCompletion(world *module.Content, event htmlui.Event, old piecetree.Snapshot) {
	ui := &model.languageUI
	wasCompletion := model.languages != nil && model.languages.panel.completion
	model.cancelLanguageAutomatic()
	model.cancelLanguageHover()
	if model.languages == nil || world == nil {
		return
	}
	model.dismissLanguagePanel()
	field, ok := world.Get[engineui.TextField](model.languageEditor().control)
	state, _ := world.Resource[*input.State]()
	if !ok || !field.Focused || field.Composition != "" || state != nil && state.Composing() || field.Anchor != field.Caret {
		return
	}
	value := snapshotText(event.Value)
	if event.Document {
		value = event.Snapshot
	}
	start, oldEnd, newEnd := old.ChangedRange(value)
	inserted := value.Slice(start, newEnd)
	last, size := utf8.DecodeLastRuneInString(inserted)
	if inserted != "" && (size != len(inserted) && event.InputType != "insertCompositionText" || strings.ContainsAny(inserted, "\r\n")) {
		return
	}
	caretByte, _ := pencodeSelectionBytes(value, field.Caret, field.Caret)
	if inserted != "" {
		last, _ = utf8.DecodeLastRuneInString(value.Slice(max(0, caretByte-4), caretByte))
	}
	doc := model.languageDocument()
	method, trigger := "", ""
	// The chosen provider owns its trigger characters. The same provider will
	// be selected when the delayed request is submitted.
	for _, candidate := range []string{"textDocument/signatureHelp", "textDocument/completion"} {
		session := model.languageProvider(doc, candidate)
		if session == nil {
			continue
		}
		capability, _ := languageAction(candidate)
		var provider struct {
			TriggerCharacters   []string `json:"triggerCharacters"`
			RetriggerCharacters []string `json:"retriggerCharacters"`
		}
		_ = json.Unmarshal(session.client.ProviderOptions(candidate, capability), &provider)
		for _, characters := range [][]string{provider.TriggerCharacters, provider.RetriggerCharacters} {
			for _, character := range characters {
				if inserted != "" && character == string(last) {
					method, trigger = candidate, character
					break
				}
			}
		}
		if method != "" {
			break
		}
		if candidate == "textDocument/completion" && (inserted != "" && isLanguageWordRune(last) || inserted == "" && oldEnd > start && wasCompletion) {
			method = candidate
		}
	}
	if method == "" {
		return
	}
	ui.completionFile, ui.completionContent = model.languageFile(), value
	ui.completionMethod, ui.trigger, ui.completionCaret = method, trigger, field.Caret
	ui.completionDue = time.Now().Add(pencodeCompletionDelay)
	model.wakeLanguageAt(ui.completionDue)
}

func (model *workspaceModel) cancelLanguageAutomatic() {
	ui := &model.languageUI
	ui.completionDue = time.Time{}
	ui.completionFile, ui.completionContent, ui.trigger = nil, piecetree.Snapshot{}, ""
}

func (model *workspaceModel) cancelLanguageHover() {
	h := &model.languageUI.hover
	if h.cancel != nil {
		h.cancel()
	}
	token := h.token + 1
	*h = pencodeLanguageHover{token: token}
}

// Active editor actions own the interaction until dismissed or completed.
// Hover detection stays suspended even when the pointer is outside their popup.
func (model *workspaceModel) languageHoverBlocked() bool {
	ui := &model.languageUI
	return ui.contextOpen || ui.completionFile != nil || model.languages != nil && (model.languages.panel.open || model.languages.panel.completion || model.languages.panel.pending)
}

func (model *workspaceModel) dismissLanguageContext() {
	ui := &model.languageUI
	ui.contextOpen, ui.contextFile, ui.contextContent = false, nil, piecetree.Snapshot{}
	ui.contextGroup, ui.contextGutter = 0, false
}

func (model *workspaceModel) runLanguageContext(world *module.Content, index int) {
	ui := &model.languageUI
	file, content, caret, anchor := ui.contextFile, ui.contextContent, ui.contextCaret, ui.contextAnchor
	model.dismissLanguageContext()
	if world == nil || index < 0 || index >= len(pencodeLanguageActions) || file == nil || file != model.languageFile() || content != file.snapshot() {
		return
	}
	world.Focus(model.languageEditor().control)
	ui.contextFocus = true
	if field := world.Mut[engineui.TextField](model.languageEditor().control); field != nil {
		field.Caret, field.Anchor = caret, anchor
	}
	model.runLanguageAction(world, pencodeLanguageActions[index].method, false)
}

func (model *workspaceModel) updateLanguageInteractions(world *module.Content, state *input.State) bool {
	if world == nil || state == nil {
		return false
	}
	ui := &model.languageUI
	ui.keysHandled = false
	if model.folderSearch.open || model.tabContext.open || model.fileContext.open || model.fileContext.dialog != "" || !model.languageEditorActive() || model.sourceState().modal() || model.sourceState().MenuOpen || model.sourceState().BranchMenuOpen || model.settingsOpen || model.quickOpen || model.closing.action != pencodeCloseNone || model.market != nil && model.market.open {
		changed := ui.contextOpen || ui.hover.open || ui.hover.link || model.languages != nil && (model.languages.panel.open || model.languages.panel.completion)
		model.cancelLanguageAutomatic()
		model.cancelLanguageHover()
		model.dismissLanguageContext()
		model.dismissLanguagePanel()
		return changed
	}
	changed := false
	if tab := model.languageDiffTab(); tab != nil {
		s := model.sourceState()
		for side := range s.diffEditors {
			if control := s.diffEditors[side].control; control != 0 && world.FocusedControl() == control {
				s.languageSide = side
			}
		}
	}
	field, _ := world.Get[engineui.TextField](model.languageEditor().control)
	file := model.languageFile()
	if ui.contextOpen && (ui.contextFile != file || ui.contextContent != file.snapshot()) {
		model.dismissLanguageContext()
		changed = true
	}
	if model.languages != nil {
		p := &model.languages.panel
		if p.job.document != nil && p.job.method != "workspace/executeCommand" && (p.job.document.file != file || p.job.content != file.snapshot() || (p.method == "textDocument/completion" || p.method == "textDocument/signatureHelp") && p.job.offset != runeOffsetBytes(file.snapshot(), field.Caret)) {
			model.dismissLanguagePanel()
			changed = true
		}
	}
	if ui.completionFile != nil {
		if ui.completionFile != file || ui.completionContent != file.snapshot() || field.Caret != ui.completionCaret || !field.Focused || state.Composing() || field.Composition != "" {
			model.cancelLanguageAutomatic()
		} else if time.Now().Before(ui.completionDue) {
			model.wakeLanguageAt(ui.completionDue)
		} else {
			model.runLanguageAction(world, ui.completionMethod, false)
			model.cancelLanguageAutomatic()
			changed = true
		}
	}
	body, bodyOK := world.HTMLNode(model.surface, "editor-body")
	if !bodyOK {
		return changed
	}
	bodyRect, _ := body.Bounds()
	zoom := max(float32(model.settings.Zoom)/100, .01)
	pointer := state.Pointer()
	x, y := pointer.X/zoom, pointer.Y/zoom
	primary := state.KeyHeld(input.KeyLeftControl) || state.KeyHeld(input.KeyRightControl)
	if runtime.GOOS == "darwin" {
		primary = state.KeyHeld(input.KeyLeftSuper) || state.KeyHeld(input.KeyRightSuper)
	}
	if ui.hover.link && !primary {
		ui.hover.link = false
		changed = true
	}
	popup := model.pointerInsideRefs(world, x, y, []string{"lsp-context", "lsp-context-submenu", "lsp-completion", "lsp-panel", "lsp-hover"})
	pointed, pointedFile, editorRect, side := model.languagePointerEditor(world, x, y)
	inside := pointed != nil && !popup && !(model.findOpen && model.pointerInsideRefs(world, x, y, []string{"find-bar"}))
	right := state.MousePressed(input.MouseRight)
	gutter := right && !popup && model.textEditorActive() && gitAnnotatable(model.activeProjectState(), file) &&
		model.pointerInsideRefs(world, x, y, []string{"editor-gutter"})
	if right && (inside || gutter) {
		model.cancelLanguageAutomatic()
		model.cancelLanguageHover()
		model.dismissLanguagePanel()
		width, height := float32(0), float32(36)
		ui.contextCaret, ui.contextAnchor = field.Caret, field.Anchor
		if !gutter {
			model.sourceState().languageSide = side
			file = pointedFile
			field, _ = world.Get[engineui.TextField](pointed.control)
			text, ox, oy := pointed.languageEditorGeometry(world, editorRect)
			caret := scene.TextCaretIndex2D(text, file.snapshot(), x-ox, y-oy)
			ui.contextCaret, ui.contextAnchor = field.Caret, field.Anchor
			if caret < min(field.Caret, field.Anchor) || caret > max(field.Caret, field.Anchor) {
				ui.contextCaret, ui.contextAnchor = caret, caret
			}
			width, height = 240, 364
		}
		ui.contextGutter = gutter
		ui.contextOpen, ui.contextFile, ui.contextContent = true, file, file.snapshot()
		ui.contextX, ui.contextY = clampLanguagePopup(x-bodyRect.X, y-bodyRect.Y, bodyRect, width, height)
		ui.contextIndex, ui.contextGroup = 0, 0
		ui.contextPointerX, ui.contextPointerY = x, y
		world.Focus(model.languageEditor().control)
		return true
	}
	if ui.contextOpen && pointer.Device == input.PointerDeviceMouse && (x != ui.contextPointerX || y != ui.contextPointerY) {
		ui.contextPointerX, ui.contextPointerY = x, y
		changed = model.hoverEditorContext(world, x, y) || changed
	}
	if state.PointerPressed() || state.MousePressed(input.MouseRight) || state.MousePressed(input.MouseMiddle) {
		if model.languages != nil && !popup && !ui.contextFocus {
			model.dismissLanguagePanel()
			changed = true
		}
		if !popup {
			model.dismissLanguageContext()
			model.cancelLanguageAutomatic()
			model.cancelLanguageHover()
			changed = true
		}
	}
	if model.languageHoverBlocked() {
		if ui.hover.file != nil || ui.hover.open || ui.hover.link {
			model.cancelLanguageHover()
			changed = true
		}
		return changed
	}
	if popup || pointer.Down || !inside || pointer.Device != input.PointerDeviceMouse {
		if !model.pointerInsideRefs(world, x, y, []string{"lsp-hover"}) && (ui.hover.file != nil || ui.hover.open || ui.hover.link) {
			model.cancelLanguageHover()
			changed = true
		}
		return changed
	}
	file = pointedFile
	offset, start, end, underline, valid := model.languageSymbolAtPointer(world, pointed, file.snapshot(), x, y, editorRect, bodyRect)
	if !valid || state.Composing() || model.languages == nil {
		if ui.hover.file != nil {
			model.cancelLanguageHover()
			changed = true
		}
		return changed
	}
	if state.MouseReleased(input.MouseLeft) && primary {
		model.sourceState().languageSide = side
		model.cancelLanguageAutomatic()
		model.cancelLanguageHover()
		model.dismissLanguageContext()
		world.Focus(model.languageEditor().control)
		if f := world.Mut[engineui.TextField](model.languageEditor().control); f != nil {
			f.Caret, f.Anchor, f.Selecting = file.snapshot().RuneOffset(offset), file.snapshot().RuneOffset(offset), false
		}
		var doc *pencodeLanguageDocument
		if model.languages != nil {
			doc = model.languages.documents[file]
		}
		action := languageSymbolAction(doc, offset)
		model.runLanguageAction(world, action, false)
		if action == "textDocument/definition" && model.languages != nil {
			model.languages.panel.controlClick = true
		}
		return true
	}
	h := &ui.hover
	if h.file != file || h.content != file.snapshot() || h.start != start || h.end != end || h.underline != underline {
		model.cancelLanguageHover()
		h = &ui.hover
		h.file, h.content, h.offset, h.start, h.end, h.underline = file, file.snapshot(), offset, start, end, underline
		h.pointerX, h.pointerY = x-bodyRect.X, y-bodyRect.Y
		h.viewport = bodyRect
		h.due = time.Now().Add(pencodeHoverDelay)
		model.wakeLanguageAt(h.due)
		changed = true
	}
	if !h.open {
		h.pointerX, h.pointerY = x-bodyRect.X, y-bodyRect.Y
	}
	var doc *pencodeLanguageDocument
	if model.languages != nil {
		doc = model.languages.documents[file]
	}
	action := languageSymbolAction(doc, offset)
	link := primary && model.languageProvider(doc, action) != nil
	if h.link != link {
		h.link = link
		changed = true
	}
	if !h.due.IsZero() {
		if time.Now().Before(h.due) {
			model.wakeLanguageAt(h.due)
		} else {
			h.due = time.Time{}
			model.requestLanguageHover()
		}
	}
	return changed
}

func languageRectContains(r htmlui.Rect, x, y float32) bool {
	return r.Width > 0 && r.Height > 0 && x >= r.X && x < r.X+r.Width && y >= r.Y && y < r.Y+r.Height
}

func clampLanguagePopup(x, y float32, body htmlui.Rect, width, height float32) (float32, float32) {
	x = max(4, min(x, body.Width-min(width, body.Width-8)-4))
	if y+height > body.Height-4 {
		y = max(4, y-height-24)
	}
	return x, max(4, min(y, body.Height-40))
}

func languageHoverPoint(x, y float32, body htmlui.Rect, width, height float32) (float32, float32) {
	const gap = 12
	x = max(4, min(x, body.Width-width-4))
	below := y + gap
	if below+height > body.Height-4 {
		below = y - gap - height
	}
	return x, max(4, min(below, body.Height-height-4))
}

func (h *pencodeLanguageHover) resetPosition(viewport htmlui.Rect) {
	h.viewport = viewport
	h.positioned = false
	// Measure from the editor origin so the pointer's distance to the right
	// edge cannot constrain the popup's intrinsic width.
	h.x, h.y = 0, 0
}

func runeOffsetBytes[V piecetree.Value](value V, offset int) int {
	return piecetree.Text(value).ByteOffset(offset)
}

func isLanguageWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

func languageWordStart[V piecetree.Value](value V, offset int) int {
	content := piecetree.Text(value)
	for offset > 0 {
		r, size := utf8.DecodeLastRuneInString(content.Slice(max(0, offset-4), offset))
		if !isLanguageWordRune(r) {
			break
		}
		offset -= size
	}
	return offset
}

func languageCompletionMatches(text, prefix string) bool {
	for _, character := range prefix {
		index := strings.IndexRune(text, character)
		if index < 0 {
			return false
		}
		text = text[index+utf8.RuneLen(character):]
	}
	return true
}

func (model *workspaceModel) requestLanguageHover() {
	if model.languages == nil || model.languageHoverBlocked() {
		return
	}
	h := &model.languageUI.hover
	model.syncLanguageDocuments()
	doc := model.languages.documents[h.file]
	session := model.languageProvider(doc, "textDocument/hover")
	if session == nil {
		return
	}
	position, err := lsp.PositionAt(doc.content, h.offset, session.client.Encoding)
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	h.token++
	job := pencodeLanguageJob{document: doc, uri: doc.uri, content: doc.content, version: doc.version, method: "textDocument/hover", params: map[string]any{"textDocument": lsp.TextDocumentIdentifier{URI: doc.uri}, "position": position}, token: h.token, offset: h.offset, hover: true, context: ctx}
	select {
	case session.jobs <- job:
	default:
		cancel()
		h.cancel = nil
	}
}

// Text hit testing shares the textarea's cached layout (including wrapping,
// variable-width glyphs, tabs and font settings) and its current scroll offset.
func (ed *pencodeEditor) languageEditorGeometry(world *module.Content, rect htmlui.Rect) (*scene.Text2D, float32, float32) {
	text := world.Mut[scene.Text2D](ed.text)
	transform, ok := world.Get[scene.UITransform](ed.text)
	if text == nil || !ok {
		return nil, 0, 0
	}
	return text, rect.X + transform.Translation.X.Value, rect.Y + transform.Translation.Y.Value
}

func (model *workspaceModel) languageSymbolAtPointer(world *module.Content, ed *pencodeEditor, content piecetree.Snapshot, x, y float32, editor, body htmlui.Rect) (offset, start, end int, underline htmlui.Rect, valid bool) {
	text, originX, originY := ed.languageEditorGeometry(world, editor)
	if text == nil || text.Text() != content {
		return
	}
	value := text.Text()
	localX, localY := x-originX, y-originY
	caret := scene.TextCaretIndex2D(text, value, localX, localY)
	cx, cy, _, caretHeight, ok := scene.TextCaretRect2D(text, value, caret)
	if !ok {
		return
	}
	if caret > 0 && (localY < cy || localY < cy+caretHeight && localX < cx) {
		caret--
	}
	token := engineui.CodeTokenAt(value, caret)
	offset, start, end = token.Offset, token.Start, token.End
	if offset >= value.Len() {
		return
	}
	r, _ := value.DecodeRune(offset)
	if !token.Quoted && !isLanguageWordRune(r) {
		return
	}
	ui := &model.languageUI
	ui.underlineRects = ui.underlineRects[:0]
	ui.underlineOriginX, ui.underlineOriginY = originX-body.X, originY-body.Y
	// String contents share one link across visual lines. Other long tokens
	// retain their underline on the hovered line.
	for i, count := 0, scene.TextLineCount2D(text); i < count; i++ {
		lineStart, lineEnd, line, _ := scene.TextLineRange2D(text, i)
		hovered := localY >= line.Y && localY < line.Y+line.Height
		if !token.Quoted && !hovered {
			continue
		}
		segmentStart, segmentEnd := max(start, lineStart), min(end, lineEnd)
		if segmentEnd <= segmentStart {
			continue
		}
		rects, bounds, ok := scene.AppendTextUnderlineRects2D(ui.underlineRects, text, i, segmentStart, segmentEnd, 1)
		if ok && bounds.Width > 0 {
			// Use the full bounds so the link underline crosses descenders.
			ui.underlineRects = append(rects[:len(ui.underlineRects)], bounds)
		}
		if hovered && ok && localX >= bounds.X && localX < bounds.X+bounds.Width {
			underline = htmlui.Rect{X: ui.underlineOriginX + bounds.X, Y: ui.underlineOriginY + bounds.Y, Width: bounds.Width, Height: bounds.Height}
			valid = true
		}
		if !token.Quoted {
			return
		}
	}
	return
}

// offset is a byte position, as used by all LSP jobs.
func (model *workspaceModel) editorPopupCaret(world *module.Content, value piecetree.Snapshot, offset int) htmlui.Rect {
	if world == nil {
		return htmlui.Rect{X: 8, Y: 8}
	}
	body, bodyOK := world.HTMLNode(model.surface, "editor-body")
	ref := "editor"
	s := model.sourceState()
	if model.languageDiffTab() != nil {
		ref = diffInputs[s.languageSide]
	}
	editor, editorOK := world.HTMLNode(model.surface, ref)
	if !bodyOK || !editorOK {
		return htmlui.Rect{X: 8, Y: 8}
	}
	bodyRect, _ := body.Bounds()
	editorRect, _ := editor.Bounds()
	if tab := model.languageDiffTab(); tab != nil {
		editorRect.X += tab.scrollApplied[s.languageSide][0]
		editorRect.Y += tab.scrollApplied[s.languageSide][1]
	}
	text, originX, originY := model.languageEditor().languageEditorGeometry(world, editorRect)
	caret := value.RuneOffset(min(offset, value.Len()))
	x, y, width, height, ok := scene.TextCaretRect2D(text, value, caret)
	if !ok {
		return htmlui.Rect{X: 8, Y: 8}
	}
	return htmlui.Rect{X: originX - bodyRect.X + x, Y: originY - bodyRect.Y + y, Width: width, Height: height}
}

func (p *pencodeLanguagePanel) setCaretAnchor(caret htmlui.Rect) {
	p.caret = caret
	p.anchorX, p.anchorY = caret.X, caret.Y+caret.Height
}

func languagePopupStyle(x, y float32) string { return fmt.Sprintf("left:%.1fpx;top:%.1fpx", x, y) }

func languageUnderlineStyle(previous string, x, y, width, height float32) string {
	var buffer [128]byte
	value := buffer[:0]
	for _, property := range [...]struct {
		name  string
		value float32
	}{{"left:", x}, {"top:", y}, {"width:", width}, {"height:", height}} {
		value = append(value, property.name...)
		value = strconv.AppendFloat(value, float64(property.value), 'f', 2, 32)
		value = append(value, "px;"...)
	}
	if previous == string(value) {
		return previous
	}
	return string(value)
}

// Measure after HTML layout so popups stay inside the code area and hovers
// return to their mouse anchor using their actual size.
func (model *workspaceModel) constrainLanguagePopups(world *module.Content) {
	body, ok := world.HTMLNode(model.surface, "editor-body")
	if !ok {
		return
	}
	viewport, ok := body.Bounds()
	if !ok {
		return
	}
	changed := false
	constrain := func(ref string, x, y *float32) {
		node, ok := world.HTMLNode(model.surface, ref)
		if !ok {
			return
		}
		bounds, ok := node.Bounds()
		if !ok {
			return
		}
		anchorX, anchorY := *x, *y
		if ref == "lsp-panel" {
			p := &model.languages.panel
			if p.job.document != nil && p.job.document.file == model.languageFile() {
				anchorX, anchorY = p.caret.X, p.caret.Y+p.caret.Height
			}
		}
		nextX := max(4, min(anchorX, viewport.Width-bounds.Width-4))
		nextY := max(4, min(anchorY, viewport.Height-bounds.Height-4))
		if ref == "lsp-hover" {
			h := &model.languageUI.hover
			nextX, nextY = languageHoverPoint(h.pointerX, h.pointerY, viewport, bounds.Width, bounds.Height)
			if !h.positioned {
				h.positioned = true
				changed = true
			}
		}
		if nextX != *x || nextY != *y {
			*x, *y = nextX, nextY
			changed = true
		}
	}
	ui := &model.languageUI
	if ui.hover.open && len(ui.hover.nodes) > 0 {
		if ui.hover.viewport.Width != viewport.Width || ui.hover.viewport.Height != viewport.Height {
			ui.hover.resetPosition(viewport)
			changed = true
		} else {
			constrain("lsp-hover", &ui.hover.x, &ui.hover.y)
		}
	}
	if ui.contextOpen {
		constrain("lsp-context", &ui.contextX, &ui.contextY)
		if ui.contextGroup != 0 {
			changed = model.positionEditorSubmenu(world) || changed
		}
	}
	if model.languages != nil {
		p := &model.languages.panel
		if p.open {
			constrain("lsp-panel", &p.anchorX, &p.anchorY)
			if p.revealSelection && p.method == "textDocument/references" && len(p.rows) != 0 {
				model.revealMenuItem(world, "lsp-results", pencodeLanguageRowRefs[p.selection%len(pencodeLanguageRowRefs)])
				p.revealSelection = false
			}
		}
		if p.completion {
			node, _ := world.HTMLNode(model.surface, "lsp-completion")
			if bounds, ok := node.Bounds(); ok {
				caret := model.editorPopupCaret(world, p.job.content, p.job.offset)
				x, y, limit := completionPlacement(caret, viewport, bounds)
				if x != p.anchorX || y != p.anchorY || limit != p.completionLimit {
					p.anchorX, p.anchorY, p.completionLimit = x, y, limit
					changed = true
				} else if p.revealSelection {
					model.revealMenuItem(world, "lsp-completion-list", pencodeCompletionRefs[p.completionIndex%len(pencodeCompletionRefs)])
					p.revealSelection = false
				}
			}
		}
	}
	if changed {
		markPencodeRootDirtyByModel(world, model)
	}
}
