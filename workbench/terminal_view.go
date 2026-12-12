package workbench

import (
	"time"
	"unicode/utf8"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/mgl32"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/terminal"
)

type terminalBackground struct {
	x, y, width int
	color       graphics.ColorRGBA
}
type terminalIMEAnchor struct {
	terminal    *pencodeTerminal
	revision    uint64
	column, row int
}

type terminalPaint struct {
	value       string
	spans       []scene.TextSpan2D
	backgrounds []terminalBackground
	underlines  []terminalBackground
	buffer      []byte
	decorations []ecs.Entity
	caret       int
	cursorSpan  int
	cursorWidth int
	runes       int
	cursorInk   graphics.ColorRGBA
}

type pencodeTerminalView struct {
	repeatAt        time.Time
	tabsActive      *pencodeTerminal
	tabsTheme       *pencodeTheme
	active          *pencodeTerminal
	theme           *pencodeTheme
	keys            []input.KeyCode
	edits           []input.TextEdit
	selectionBuffer []byte
	tabs            sourceVNodeView
	tabScroll       pencodeTabScroll
	ime             terminalIMEAnchor
	context         pencodeTerminalContext
	terminalPaint
	control, text  ecs.Entity
	tabsCount      int
	scroll         int
	repeatKey      input.KeyCode
	firstRow       int
	revision       uint64
	tabsGeneration uint64
}

func (m *workspaceModel) renderTerminal(view *htmlui.View) {
	view.Attr("status-terminal", "title", m.shortcutTitle(m.tr("切换终端"), "terminal-toggle"))
	view.Attr("terminal-new", "title", m.shortcutTitle(m.tr("新建终端"), "terminal-new"))
	active := m.bottom.active == pencodePanelTerminal
	view.Attr("status-terminal", "aria-expanded", boolAttribute(active))
	setPanelVisible(view, "terminal-pane", active)
	setPanelVisible(view, "terminal-tools", active)
	for _, ref := range [...]string{"status-terminal", "terminal-new"} {
		view.Event(ref, htmlui.EventClick)
	}
	if active {
		view.Attr("bottom-panel", "class", "pencode-bottom-panel pencode-terminal-panel")
	} else {
		view.Attr("bottom-panel", "class", "pencode-bottom-panel")
	}
	m.renderTerminalContext(view, active)
	if !active {
		return
	}
	t := m.terminalState()
	v := &m.terminalView
	if v.tabs.used == 0 || v.tabsGeneration != t.nextID || v.tabsCount != len(t.items) || v.tabsActive != t.active || v.tabsTheme != m.workbenchTheme {
		v.tabsGeneration, v.tabsCount, v.tabsActive, v.tabsTheme = t.nextID, len(t.items), t.active, m.workbenchTheme
		b := &v.tabs
		b.reset()
		for _, item := range t.items {
			class, foreground, tabindex := "pencode-terminal-tab", "tab.inactiveForeground", "-1"
			if item == t.active {
				class, foreground, tabindex = class+" active", "tab.activeForeground", "0"
			}
			b.open("div", item.id, "class", class, "role", "presentation")
			if item == t.active {
				b.attr("id", "active-terminal-tab")
			}
			b.text("button", item.selectRef, item.label, "id", item.selectRef, "type", "button", "role", "tab", "aria-selected", boolAttribute(item == t.active), "aria-controls", "terminal-pane", "tabindex", tabindex, "title", item.root)
			b.open("button", item.closeRef, "id", item.closeRef, "type", "button", "class", "pencode-icon-button", "title", m.tr("关闭终端"), "aria-label", m.tr("关闭 ")+item.label)
			b.text("img", "close", "", "src", m.themedIcon("icons/close.svg", foreground), "alt", "", "class", "pencode-close-icon")
			b.close()
			b.close()
		}
	}
	view.Keyed("terminal-tabs", v.tabs.nodes())
	if t.active != nil {
		view.Attr("terminal-pane", "aria-labelledby", t.active.selectRef)
	} else {
		view.Attr("terminal-pane", "aria-labelledby", "status-terminal")
	}
	m.prepareTerminalView()
	view.Text("terminal-content", v.value)
}
func terminalColor(c terminal.Color, fallback graphics.ColorRGBA) graphics.ColorRGBA {
	if c == terminal.Default {
		return fallback
	}
	return graphics.ColorFromRGB(uint8(c>>16), uint8(c>>8), uint8(c))
}
func (m *workspaceModel) prepareTerminalView() {
	v := &m.terminalView
	t := m.terminals
	if t == nil || t.active == nil {
		v.active = nil
		v.value = ""
		v.reset()
		return
	}
	item := t.active
	s := item.screen
	if s.Alternate() {
		item.scroll = 0
	}
	item.scroll = max(0, min(item.scroll, len(s.History)/s.Cols))
	if v.active == item && v.revision == s.Revision && v.scroll == item.scroll && v.theme == m.workbenchTheme {
		return
	}
	v.active, v.revision, v.scroll, v.theme = item, s.Revision, item.scroll, m.workbenchTheme
	v.reset()
	foreground, background := m.terminalColors()
	s.DefaultForeground = terminal.Color(uint32(foreground.R*255)<<16 | uint32(foreground.G*255)<<8 | uint32(foreground.B*255))
	s.DefaultBackground = terminal.Color(uint32(background.R*255)<<16 | uint32(background.G*255)<<8 | uint32(background.B*255))
	cx, cy := s.Cursor()
	v.firstRow = int(s.Scrolled) - item.scroll
	for row := 0; row < s.Rows; row++ {
		line := v.firstRow + row
		cursor := -1
		if row == cy+item.scroll {
			cursor = cx
		}
		v.appendRow(terminalRow(s, line), row, cursor, foreground, background)
		if row < s.Rows-1 {
			v.buffer = append(v.buffer, '\n')
			v.runes++
		}
	}
	v.value = string(v.buffer)
}
func (m *workspaceModel) terminalColors() (graphics.ColorRGBA, graphics.ColorRGBA) {
	if m.workbenchTheme == nil {
		return graphics.White, graphics.Black
	}
	return pencodeSyntaxColor(m.syntaxTheme.EditorForeground()), pencodeSyntaxColor(m.syntaxTheme.EditorBackground())
}

func (v *terminalPaint) reset() {
	v.buffer, v.spans = v.buffer[:0], v.spans[:0]
	v.backgrounds, v.underlines = v.backgrounds[:0], v.underlines[:0]
	v.runes, v.cursorSpan = 0, -1
}

func (v *terminalPaint) appendRow(cells []terminal.Cell, row, cursor int, foreground, background graphics.ColorRGBA) {
	for col := 0; col < len(cells); {
		c := cells[col]
		width := max(1, int(c.Width))
		ink := c.Foreground
		if c.Bold {
			for i, color := range terminal.Palette[:8] {
				if ink == color {
					ink = terminal.Palette[i+8]
					break
				}
			}
		}
		fg, bg := terminalColor(ink, foreground), terminalColor(c.Background, background)
		if c.Inverse {
			fg, bg = bg, fg
		}
		onCursor := col <= cursor && cursor < col+width
		if onCursor {
			v.caret, v.cursorWidth, v.cursorInk = v.runes, width, fg
			v.cursorSpan = len(v.spans)
		}
		start := len(v.buffer)
		r := c.Rune
		if r == 0 {
			r = ' '
		}
		v.buffer = utf8.AppendRune(v.buffer, r)
		v.runes++
		for _, combining := range c.Combining {
			if combining == 0 {
				break
			}
			v.buffer = utf8.AppendRune(v.buffer, combining)
			v.runes++
		}
		end := len(v.buffer)
		if n := len(v.spans); !onCursor && n > 0 && n-1 != v.cursorSpan && v.spans[n-1].Color == fg && v.spans[n-1].End == start {
			v.spans[n-1].End = end
		} else {
			v.spans = append(v.spans, scene.TextSpan2D{Start: start, End: end, Color: fg})
		}
		if bg != background {
			n := len(v.backgrounds)
			if n > 0 && v.backgrounds[n-1].color == bg && v.backgrounds[n-1].y == row && v.backgrounds[n-1].x+v.backgrounds[n-1].width == col {
				v.backgrounds[n-1].width += width
			} else {
				v.backgrounds = append(v.backgrounds, terminalBackground{col, row, width, bg})
			}
		}
		if c.Underline {
			n := len(v.underlines)
			if n > 0 && v.underlines[n-1].color == fg && v.underlines[n-1].y == row && v.underlines[n-1].x+v.underlines[n-1].width == col {
				v.underlines[n-1].width += width
			} else {
				v.underlines = append(v.underlines, terminalBackground{col, row, width, fg})
			}
		}

		col += width
	}
}

func (m *workspaceModel) syncTerminalTabScroll(world *module.Content) {
	node, ok := world.HTMLNode(m.surface, "terminal-tabs")
	if !ok {
		return
	}
	area, ok := node.ScrollContainer()
	if !ok {
		m.terminalView.tabScroll = pencodeTabScroll{}
		return
	}
	scroll := world.Mut[scene.UIScroll](area)
	if scroll == nil || m.terminals == nil {
		return
	}
	next := pencodeTabScroll{area: area, terminal: m.terminals.active, viewportWidth: scroll.ViewportSize.X(), contentWidth: scroll.ContentSize.X()}
	if m.terminalView.tabScroll == next {
		return
	}
	m.terminalView.tabScroll = next
	m.revealTab(world, node, "active-terminal-tab", scroll)
}

func (m *workspaceModel) bindTerminal(world *module.Content, caretVisible bool) {
	v := &m.terminalView
	visible := m.bottom.active == pencodePanelTerminal && m.screen == pencodeWorkspace
	if !visible {
		for _, e := range v.decorations {
			world.SetIfChanged(e, scene.Visibility{})
		}
		return
	}
	m.syncTerminalTabScroll(world)
	bound := false
	if m.terminals != nil {
		for _, item := range m.terminals.items {
			for i, ref := range [...]string{item.selectRef, item.closeRef} {
				node, ok := world.HTMLNode(m.surface, ref)
				if !ok {
					continue
				}
				binding := &item.bindings[i]
				if binding.node == node {
					continue
				}
				if binding.handler == nil {
					binding.handler = func(*htmlui.PointerEvent) {
						m.terminalEvent(ref)
						markPencodeRootDirtyByModel(world, m)
					}
				}
				binding.node = node
				node.OnClick(binding.handler)
				bound = true
			}
		}
	}
	if bound {
		if err := world.SyncHTML(); err != nil {
			m.setActiveStatus(err.Error())
		}
	}
	control, ok := world.HTMLControl(m.surface, "terminal-content")
	if !ok {
		return
	}
	if v.control != control {
		for _, e := range v.decorations {
			world.Despawn(e)
		}
		v.decorations = v.decorations[:0]
		v.control = control
		v.text, _ = world.FindPart[engineui.ValuePart, scene.Text2D](control)
		_ = world.Insert(control, engineui.TextFieldKeyHandler{Handle: m.terminalKeys})
		_ = world.Insert(control, scene.FocusedInputHandler{Handle: m.terminalInput})
	}
	if !world.IsAlive(v.text) {
		v.text, _ = world.FindPart[engineui.ValuePart, scene.Text2D](control)
	}

	text := world.Mut[scene.Text2D](v.text)
	if text == nil {
		if m.app != nil {
			m.app.RequestRender()
		}
		return
	}
	if m.terminals != nil && m.terminals.focus {
		m.terminals.focus = !world.Focus(control)
		if m.app != nil {
			m.app.RequestRender()
		}
	}
	font := m.codeFont()
	if font != nil {
		text.Font = font
	}
	if binding := world.Mut[htmlui.ControlTextFont](control); binding != nil {
		binding.Font = font
	} else {
		_ = world.Insert(control, htmlui.ControlTextFont{Font: font})
	}
	if m.workbenchTheme != nil {
		style := m.workbenchTheme.editorStyle
		style.Value.Caret.Background.Fill.A = 0
		if existing := world.Mut[engineui.StyleOverride[engineui.TextFieldStyle]](control); existing != nil {
			*existing = style
		} else {
			_ = world.Insert(control, style)
		}
	}
	text.WrapMode = scene.TextWrapNone
	text.Spans = v.spans
	area := world.Mut[engineui.Textarea](control)
	if area != nil {
		area.Wrap = false
		area.DisableHorizontalScroll = true
		area.CaptureTab = true
		area.BarSize = -1
		area.ScrollX, area.ScrollY = 0, 0
	}
	if m.terminals == nil || m.terminals.active == nil {
		for _, e := range v.decorations {
			world.SetIfChanged(e, scene.Visibility{})
		}
		return
	}
	item := m.terminals.active
	s := item.screen
	link, ok := world.Get[htmlui.ControlText](v.text)
	if !ok {
		return
	}
	width, height, ok := scene.MeasureTextValue2D(text, "M")
	if !ok || width <= 0 || height <= 0 {
		return
	}
	cols, rows := max(2, int(link.Content.Width/width)), max(1, int(link.Content.Height/height))
	if cols != s.Cols || rows != s.Rows {
		item.selection = terminalTextSelection{}
		s.Resize(cols, rows)
		item.session.Resize(s.Cols, s.Rows)
		markPencodeRootDirtyByModel(world, m)
		if m.app != nil {
			m.app.RequestRender()
		}
	}

	transform, _ := world.Get[scene.UITransform](v.text)
	stack, _ := world.Get[scene.UIStackIndex](v.text)
	used := v.paintRows(world, control, stack, transform, width, height, 0, s.Rows)

	if v.cursorSpan >= 0 && v.cursorSpan < len(v.spans) {
		span := &v.spans[v.cursorSpan]
		span.Color = v.cursorInk
		if caretVisible && s.CursorVisible && m.terminalFocused(world) && item.scroll == 0 && !item.exited {
			if x, y, _, h, ok := scene.TextCaretRect2D(text, text.Value, v.caret); ok {
				color, ink := text.Color, graphics.Black
				if m.workbenchTheme != nil {
					color = pencodeSyntaxColor(themeForeground(m.syntaxTheme, m.syntaxTheme.Colors.EditorCursorForeground))
					ink = pencodeSyntaxColor(m.syntaxTheme.EditorBackground())
				}
				span.Color = ink
				caretTransform := scene.UITransformFromXY(transform.Translation.X.Value+x, transform.Translation.Y.Value+y)
				// Paint above the selection and below the glyph.
				caretTransform.LinearMatrix = mgl32.Translate3D(0, 0, 1)
				v.terminalQuad(world, &used, control, stack-1, caretTransform, float32(v.cursorWidth)*width, h, color)
			}
		}
	}
	for _, e := range v.decorations[used:] {
		world.SetIfChanged(e, scene.Visibility{})
	}
}

// Publish after native caret synchronization so selection cannot replace the
// shell's IME anchor. Keep its cell stable throughout one composition, even
// when a full-screen application moves the cursor while redrawing.
func (m *workspaceModel) syncTerminalIME(world *module.Content, state *input.State) {
	v := &m.terminalView
	if m.screen != pencodeWorkspace || !m.terminalFocused(world) || m.terminals == nil || m.terminals.active == nil {
		v.ime = terminalIMEAnchor{}
		return
	}
	// Content.Resource returns an isolated input copy. Position the native
	// session through the live state supplied by the application system.
	if state == nil {
		return
	}
	item := m.terminals.active
	revision := state.TextInputConfig().Revision
	if !state.Composing() || v.ime.terminal != item || v.ime.revision != revision {
		column, row := item.screen.Cursor()
		v.ime = terminalIMEAnchor{terminal: item, revision: revision, column: column, row: row}
	}
	text := world.Ref[scene.Text2D](v.text)
	transform := world.Ref[scene.UIGlobalTransform](v.text)
	if text == nil || transform == nil {
		return
	}
	width, height, ok := scene.MeasureTextValue2D(text, "M")
	if !ok || width <= 0 || height <= 0 {
		return
	}
	// The text transform includes content padding, parent transforms and zoom.
	matrix := transform.Matrix.Mul4(mgl32.Translate3D(float32(v.ime.column)*width, float32(v.ime.row)*height, 0))
	x, y, right, bottom, ok := scene.BoundsInSpace2D(matrix, scene.AnchorTopLeft, width, height, true)
	if ok {
		state.SetTextInputCaret(input.TextInputRect{X: x, Y: y, Width: right - x, Height: bottom - y})
	}
}

func (v *terminalPaint) paintRows(world *module.Content, control ecs.Entity, stack scene.UIStackIndex, transform scene.UITransform, width, height float32, first, end int) (used int) {
	bodyStack, _ := world.Get[scene.UIStackIndex](control)
	x, y := transform.Translation.X.Value, transform.Translation.Y.Value
	for _, bg := range v.backgrounds {
		if bg.y < first || bg.y >= end {
			continue
		}
		backgroundTransform := scene.UITransformFromXY(x+float32(bg.x)*width, y+float32(bg.y)*height)
		// Paint just above the control body, below the native selection layer.
		backgroundTransform.LinearMatrix = mgl32.Translate3D(0, 0, 1)
		v.terminalQuad(world, &used, control, bodyStack, backgroundTransform, float32(bg.width)*width, height, bg.color)
	}
	for _, line := range v.underlines {
		if line.y < first || line.y >= end {
			continue
		}
		lineTransform := scene.UITransformFromXY(x+float32(line.x)*width, y+float32(line.y+1)*height-1)
		v.terminalQuad(world, &used, control, stack, lineTransform, float32(line.width)*width, 1, line.color)
	}

	return used
}

func (v *terminalPaint) terminalQuad(world *module.Content, used *int, parent ecs.Entity, stack scene.UIStackIndex, transform scene.UITransform, width, height float32, color graphics.ColorRGBA) {
	if *used == len(v.decorations) {
		bundle := ecs.NewBundle(9)
		bundle.Put(transform)
		bundle.Put(scene.UIGlobalTransform{})
		bundle.Put(scene.Parent{Entity: parent})
		bundle.Put(scene.AnchorTopLeft)
		bundle.Put(scene.Visibility{})
		bundle.Put(scene.Size2D{})
		bundle.Put(scene.NewSprite2D())
		bundle.Put(stack)
		v.decorations = append(v.decorations, world.Spawn(bundle))
	}
	e := v.decorations[*used]
	*used++
	world.SetIfChanged(e, stack)
	world.SetIfChanged(e, scene.Visibility{Visible: true})
	world.SetIfChanged(e, scene.Size2D{Width: width, Height: height})
	world.SetIfChanged(e, transform)
	sprite := world.Mut[scene.Sprite2D](e)
	sprite.Shape = scene.RoundedRectShape2D(color, 0)
	sprite.Width, sprite.Height = width, height
}
