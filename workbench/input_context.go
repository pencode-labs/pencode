package workbench

import (
	"unicode/utf8"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/html/markup"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
)

type pencodeInputContext struct {
	selection            *pencodeExtensionTextSelection
	value                string
	target               ecs.Entity
	caret, anchor, index int
	pinRow               int
	x, y                 float32
	open, focus, restore bool
	activate             bool
}

const inputContextPinRow = 5

var pencodeInputContextRefs = [...]string{
	"input-context-cut", "input-context-copy", "input-context-paste", "input-context-delete", "input-context-select-all", "input-context-pin-row",
}

type pencodeInputContextProps struct {
	Model    *workspaceModel
	Index    int
	X, Y     float32
	Enabled  [len(pencodeInputContextRefs)]bool
	Open     bool
	Activate bool
	Unpin    bool
}

func newInputContextDefinition() (*htmlui.Definition[pencodeInputContextProps, struct{}], error) {
	template, err := htmlui.BuildTemplate(func(b *markup.Builder) {
		b.Open("div", "id", "input-context", "data-ref", "input-context", "class", "pencode-editor-context pencode-input-context", "role", "menu", "aria-label", "文本操作", "hidden", "")
		b.TextElement("button", "剪切", "id", "input-context-cut", "data-ref", "input-context-cut", "type", "button", "role", "menuitem", "tabindex", "-1")
		b.TextElement("button", "复制", "id", "input-context-copy", "data-ref", "input-context-copy", "type", "button", "role", "menuitem", "tabindex", "-1")
		b.TextElement("button", "粘贴", "id", "input-context-paste", "data-ref", "input-context-paste", "type", "button", "role", "menuitem", "tabindex", "-1")
		b.TextElement("button", "删除", "id", "input-context-delete", "data-ref", "input-context-delete", "type", "button", "role", "menuitem", "tabindex", "-1")
		b.Element("div", "class", "pencode-context-separator", "role", "separator")
		b.TextElement("button", "全选", "id", "input-context-select-all", "data-ref", "input-context-select-all", "type", "button", "role", "menuitem", "tabindex", "-1")
		b.TextElement("button", "固定行", "id", "input-context-pin-row", "data-ref", "input-context-pin-row", "type", "button", "role", "menuitem", "tabindex", "-1")
		b.End()
	})
	if err != nil {
		return nil, err
	}
	return htmlui.Define(template, "", htmlui.Behavior[pencodeInputContextProps, struct{}]{
		Render: func(c htmlui.RenderContext[pencodeInputContextProps, struct{}], view *htmlui.View) {
			p := c.Props
			if !p.Open {
				view.Attr("input-context", "hidden", "")
				return
			}
			view.RemoveAttr("input-context", "hidden")
			view.Attr("input-context", "aria-label", p.Model.tr("文本操作"))
			labels := [...]string{"剪切", "复制", "粘贴", "删除", "全选", "固定行"}
			if p.Unpin {
				labels[inputContextPinRow] = "取消固定行"
			}
			view.Attr("input-context", "style", languagePopupStyle(p.X, p.Y))
			for i, ref := range pencodeInputContextRefs {
				if i == inputContextPinRow {
					if !p.Enabled[i] {
						view.Attr(ref, "hidden", "")
						continue
					}
					view.RemoveAttr(ref, "hidden")
				}
				view.Text(ref, p.Model.tr(labels[i]))
				view.Event(ref, htmlui.EventClick)
				setContextMenuEnabled(view, ref, p.Enabled[i])
				class := ""
				if i == p.Index {
					class = "active"
				}
				view.Attr(ref, "class", class)
			}
		},
		HandleEvent: func(c *htmlui.ComponentEventContext[pencodeInputContextProps, struct{}]) {
			if c.Event.Kind == htmlui.EventClick {
				c.Props.Model.runInputContextEdit(c.World, c.Ref)
			}
		},
		Update: func(c *htmlui.ComponentContext[pencodeInputContextProps, struct{}]) {
			if c.Props.Activate {
				m := c.Props.Model
				m.inputContext.activate = false
				m.runInputContextEdit(c.World, pencodeInputContextRefs[m.inputContext.index])
			}
		},
	})
}

func inputContextEnabled(field engineui.TextField, readOnly bool) [len(pencodeInputContextRefs)]bool {
	selected := field.Caret != field.Anchor
	return [len(pencodeInputContextRefs)]bool{
		selected && !readOnly && !field.Password, selected && !field.Password,
		!readOnly, selected && !readOnly, field.Value != "",
	}
}

func (c *pencodeInputContext) enabled(field engineui.TextField, readOnly bool) [len(pencodeInputContextRefs)]bool {
	if c.selection != nil {
		return [len(pencodeInputContextRefs)]bool{false, c.selection.selected(), false, false, true, c.pinRow != 0}
	}
	return inputContextEnabled(field, readOnly)
}

func (m *workspaceModel) renderInputContext(view *htmlui.View, definition *htmlui.Definition[pencodeInputContextProps, struct{}]) {
	c := &m.inputContext
	p := pencodeInputContextProps{Model: m, Open: c.open, Activate: c.activate, Index: c.index, X: c.x, Y: c.y}
	if c.open {
		field, _ := m.fontResources.Get[engineui.TextField](c.target)
		control, _ := m.fontResources.Get[htmlui.Control](c.target)
		field.Caret, field.Anchor = c.caret, c.anchor
		p.Enabled = c.enabled(field, control.ReadOnly)
		p.Unpin = c.pinRow != 0 && c.selection.grid != nil && c.selection.grid.pinnedRow == c.pinRow
	}
	view.AppendComponentChild("input-context-slot", 1, definition, p, struct{}{})
}

// Use the native hover receiver so clipping, scroll offsets, and overlays are
// resolved by the same hit test that focuses and edits the control.
func (m *workspaceModel) updateInputContext(world *module.Content, state *input.State) (handled, changed bool) {
	c := &m.inputContext
	if c.restore {
		return true, false
	}
	pointer := state.Pointer()
	zoom := max(float32(m.settings.Zoom)/100, .01)
	x, y := pointer.X/zoom, pointer.Y/zoom
	if c.open {
		field, ok := world.Get[engineui.TextField](c.target)
		control, _ := world.Get[htmlui.Control](c.target)
		if c.selection != nil && !c.selection.valid(world) || c.selection == nil && (!ok || control.Disabled || field.Value != c.value) {
			c.open = false
			return false, true
		}
		inside := m.pointerInsideRefs(world, x, y, []string{"input-context"})
		if inside {
			if pointer.DeltaX != 0 || pointer.DeltaY != 0 {
				enabled := c.enabled(field, control.ReadOnly)
				for i, ref := range pencodeInputContextRefs {
					if enabled[i] && i != c.index && m.pointerInsideRefs(world, x, y, []string{ref}) {
						c.index, c.focus = i, true
						return true, true
					}
				}
			}
		} else if state.PointerPressed() || state.MousePressed(input.MouseRight) || state.MousePressed(input.MouseMiddle) || pointer.WheelX != 0 || pointer.WheelY != 0 {
			c.open = false
			changed = true
		}
		if c.open {
			if m.uiKey(state, input.KeyEnter) || m.uiKey(state, input.KeySpace) {
				c.activate = true
				return true, true
			}
			if m.uiKey(state, input.KeyEscape) || m.uiKey(state, input.KeyTab) {
				c.open, c.restore = false, true
				return true, true
			}
			step := 0
			if m.uiKey(state, input.KeyDown) {
				step = 1
			} else if m.uiKey(state, input.KeyUp) {
				step = -1
			}
			if step != 0 {
				enabled := c.enabled(field, control.ReadOnly)
				for range len(enabled) {
					c.index = (c.index + step + len(enabled)) % len(enabled)
					if enabled[c.index] {
						break
					}
				}
				c.focus = true
				return true, true
			}
			return true, false
		}
	}
	if !state.MousePressed(input.MouseRight) || state.Composing() {
		return false, changed
	}
	panes := &m.sourceState().diffEditors
	for entity, access := range world.Query2[engineui.TextField, scene.InputState2D]() {
		if !access.B.Get().Hovered || entity == panes[0].control || entity == panes[1].control || entity == m.editor.control || entity == m.terminalView.control {
			continue
		}
		control, _ := world.Get[htmlui.Control](entity)
		target, _ := world.Get[scene.InputTarget2D](entity)
		if control.Disabled || target.Disabled {
			continue
		}
		root, ok := world.HTMLNode(m.surface, "pencode-root")
		if !ok {
			break
		}
		bounds, _ := root.Bounds()
		field := access.A.Get()
		*c = pencodeInputContext{target: entity, value: field.Value, caret: field.Caret, anchor: field.Anchor, open: true, focus: true}
		c.x, c.y = clampLanguagePopup(x-bounds.X, y-bounds.Y, bounds, 240, 160)
		enabled := inputContextEnabled(field, control.ReadOnly)
		for c.index < len(enabled)-1 && !enabled[c.index] {
			c.index++
		}
		m.fileContext.open, m.terminalView.context.open = false, false
		m.dismissLanguageContext()
		m.cancelLanguageHover()
		return true, true
	}
	return false, changed
}

// Run edits through the normal native input message pipeline, including the
// editable host's cancellable beforeinput event and extension input bindings.
func (m *workspaceModel) runInputContextEdit(world *ecs.World, ref string) {
	c := &m.inputContext
	if c.selection != nil {
		if !c.open || !c.selection.valid(m.fontResources) {
			return
		}
		switch ref {
		case "input-context-copy":
			state, _ := world.GetResource[*input.State]()
			c.selection.copy(state)
		case "input-context-select-all":
			c.selection.selectAll()
		case "input-context-pin-row":
			if c.pinRow == 0 || c.selection.grid == nil {
				return
			}
			c.selection.grid.togglePin(m.fontResources, c.pinRow)
		default:
			return
		}
		c.open, c.restore = false, true
		markPencodeRootDirtyByModel(m.fontResources, m)
		return
	}
	field := world.GetMut[engineui.TextField](c.target)
	control, _ := world.Get[htmlui.Control](c.target)
	if !c.open || field == nil || control.Disabled || field.Value != c.value || !scene.IsInteractive(world, c.target) {
		return
	}
	selection := *field
	selection.Caret, selection.Anchor = c.caret, c.anchor
	enabled := inputContextEnabled(selection, control.ReadOnly)
	index := -1
	for i, candidate := range pencodeInputContextRefs {
		if candidate == ref {
			index = i
			break
		}
	}
	if index < 0 || !enabled[index] {
		return
	}
	c.open, c.restore = false, true
	defer markPencodeRootDirtyByModel(m.fontResources, m)
	field.Caret, field.Anchor, field.Selecting = c.caret, c.anchor, false
	if index == 4 {
		c.caret, c.anchor = utf8.RuneCountInString(field.Value), 0
		field.Caret, field.Anchor = c.caret, c.anchor
		return
	}
	state, _ := world.GetResource[*input.State]()
	target, caret, anchor, original := c.target, c.caret, c.anchor, field.Value
	var edit input.TextEdit
	inputType := "deleteContentBackward"
	switch index {
	case 0, 1:
		begin, finish := pencodeSelectionBytes(original, min(caret, anchor), max(caret, anchor))
		text := original[begin:finish]
		if index == 1 {
			state.SetClipboardText(text, nil)
			return
		}
		state.SetClipboardText(text, func(ok bool) {
			if !ok || state.Composing() || c.open || c.target != target || !scene.IsInteractive(world, target) {
				return
			}
			if !c.restore && m.fontResources.FocusedControl() != target {
				return
			}
			field := world.GetMut[engineui.TextField](target)
			control, _ := world.Get[htmlui.Control](target)
			if field == nil || field.Value != original || field.Caret != caret || field.Anchor != anchor || control.Disabled || control.ReadOnly || field.Password {
				return
			}
			c.applyEdit(world, state, field, input.TextEdit{Command: input.TextCommandBackspace}, "deleteByCut")
			markPencodeRootDirtyByModel(m.fontResources, m)
		})
		return
	case 2:
		ui := &m.actions.ui
		for _, s := range [...]*pencodeExtensionSurface{ui.overlay, ui.panel, ui.editor} {
			if s != nil && s.live() && s.pasteClipboard(state, target, readClipboardFiles, readClipboardImage) {
				return
			}
		}
		value, ok := state.ClipboardText()
		if !ok || value == "" {
			return
		}
		inputType, edit.Text = "insertFromPaste", value
	case 3:
		edit.Command = input.TextCommandBackspace
	}
	c.applyEdit(world, state, field, edit, inputType)
}

func (c *pencodeInputContext) applyEdit(world *ecs.World, state *input.State, field *engineui.TextField, edit input.TextEdit, inputType string) {
	target, anchor, caret := c.target, c.anchor, c.caret
	control, isControl := world.Get[htmlui.Control](target)
	start, end := min(caret, anchor), max(caret, anchor)
	editable, isEditable := world.Get[htmlui.Editable](target)
	if isEditable {
		event := htmlui.DispatchAction(world, htmlui.Event{Entity: editable.Owner, Target: target, ID: editable.ID,
			Kind: htmlui.EventBeforeInput, Value: field.Value, InputType: inputType, Data: edit.Text,
			Anchor: anchor, Focus: caret, Bubbles: true, Cancelable: true})
		world.WriteMessage(event)
		if event.DefaultPrevented {
			return
		}
	}
	multiline := world.Has[engineui.Textarea](target) || isEditable
	apply := state.ApplyTextEditsInRange
	if field.Buffer != nil {
		apply = field.Buffer.ApplyTextEditsInRange
	}
	value, caret, _ := apply(field.Value, start, end, field.MaxRunes, multiline, []input.TextEdit{edit})
	if value == field.Value {
		return
	}
	previous := *field
	field.Value, field.Caret, field.Anchor, field.Composition = value, caret, caret, ""
	field.RecordEdit(previous)
	c.caret, c.anchor = caret, caret
	if number := world.GetMut[engineui.NumberInput](target); number != nil {
		number.Changed = true
	}
	if isEditable {
		htmlui.SetEditableValue(world, target, value)
		htmlui.SetEditableSelection(world, target, caret, caret)
		world.WriteMessage(htmlui.Event{Entity: editable.Owner, Target: target, ID: editable.ID,
			Kind: htmlui.EventInput, Value: value, InputType: inputType, Data: edit.Text,
			Anchor: caret, Focus: caret, Bubbles: true})
	} else {
		world.WriteMessage(engineui.InputEvent[string]{Entity: target, Value: value})
		if isControl {
			htmlui.CommitTextEdit(world, target)
			htmlui.PublishEvent(world, htmlui.Event{Entity: control.Owner, Target: target, ID: control.ID,
				FormID: control.FormID, Name: control.Name, Kind: htmlui.EventInput, Value: value, Bubbles: true})
		}
	}
}

func (m *workspaceModel) syncInputContext(world *module.Content) {
	c := &m.inputContext
	if c.restore {
		c.restore = false
		if c.selection != nil && c.selection.valid(world) {
			c.selection.focus(world, m)
		}
		if world.Focus(c.target) {
			if field := world.Mut[engineui.TextField](c.target); field != nil {
				field.Caret, field.Anchor, field.Selecting = c.caret, c.anchor, false
			}
		}
	}
	if !c.open {
		c.value = ""
		return
	}
	if c.focus {
		if control, ok := world.HTMLControl(m.surface, pencodeInputContextRefs[c.index]); ok && world.Focus(control) {
			c.focus = false
		}
	}
	menu, menuOK := world.HTMLNode(m.surface, "input-context")
	root, rootOK := world.HTMLNode(m.surface, "pencode-root")
	if menuOK && rootOK {
		bounds, _ := menu.Bounds()
		viewport, _ := root.Bounds()
		x, y := clampLanguagePopup(c.x, c.y, viewport, bounds.Width, bounds.Height)
		if x != c.x || y != c.y {
			c.x, c.y = x, y
			markPencodeRootDirtyByModel(world, m)
		}
	}
}

// Onix clears the native selection rectangles when focus moves to the menu.
func (m *workspaceModel) syncInputContextSelection(world *module.Content) {
	c := &m.inputContext
	if !c.open || c.selection != nil || c.caret == c.anchor {
		return
	}
	part, ok := world.FindPart[engineui.SelectionPart, engineui.SurfaceStyle](c.target)
	if !ok {
		return
	}
	value, ok := world.FindPart[engineui.ValuePart, scene.Text2D](c.target)
	if !ok {
		return
	}
	text := world.Ref[scene.Text2D](value)
	rects := world.Mut[scene.UIVisualRects2D](part)
	if text == nil || rects == nil {
		return
	}
	transform, _ := world.Get[scene.UITransform](value)
	control, _ := world.Get[htmlui.Control](c.target)
	x, y := transform.Translation.X.Value, transform.Translation.Y.Value
	rows := (*rects)[:0]
	for rect := range scene.TextSelectionRects2D(text, text.Value, c.anchor, c.caret, -y, control.PaddingBox.Height-y) {
		rect.X += x
		rect.Y += y
		rows = append(rows, rect)
	}
	*rects = rows
	world.SetIfChanged(part, scene.Visibility{Visible: len(rows) != 0})
}
