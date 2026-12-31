package workbench

import (
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/peb"
)

var dockToolsInfo = [...]struct{ ref, icon, name string }{
	pencodePanelProblems:      {"status-problems", "icons/warning.svg", "问题"},
	pencodePanelOutput:        {"status-output", "icons/list.svg", "输出"},
	pencodePanelSourceControl: {"status-source-control", "icons/git-branch.svg", "源代码管理"},
	pencodePanelTerminal:      {"status-terminal", "icons/terminal.svg", "终端"},
	pencodePanelExtension:     {"", "icons/extensions.svg", "扩展"},
	pencodePanelPorts:         {"status-ports", "icons/globe.svg", "端口"},
	pencodePanelDebug:         {"status-debug", "icons/debug-start.svg", "调试"},
}

func (m *workspaceModel) statusButtonHit(world *module.Content, ref string, x, y float32) bool {
	box, ok := m.extensionAnchorBounds(world, ref)
	return ok && languageRectContains(box, x, y)
}

func (m *workspaceModel) dockSource(world *module.Content, x, y float32) dockDrag {
	switch {
	case m.pointerInsideRefs(world, x, y, []string{"sidebar-actions"}) && !m.pointerInsideRefs(world, x, y, []string{"collapse-directories", "reveal-active-file", "reload-from-disk"}):
		return dockDrag{source: dockTree}
	case m.pointerInsideRefs(world, x, y, []string{"editor-grip"}):
		return dockDrag{source: dockEditor}
	case m.pointerInsideRefs(world, x, y, []string{"tabs"}):
		// Leave file tabs (including their close buttons) to tab sorting.
		n := len(m.tabLayout)
		for n > 0 && m.tabLayout[n-1].pane != nil {
			n--
		}
		if n > 0 {
			last, _ := world.HTMLNode(m.surface, m.tabLayout[n-1].id)
			box, ok := last.Bounds()
			if scroll := world.Ref[scene.UIScroll](m.tabScroll.area); scroll != nil {
				x -= scroll.Position.X()
			}
			if !ok || x < box.X+box.Width {
				return dockDrag{}
			}
		}
		return dockDrag{source: dockEditor}
	case m.pointerInsideRefs(world, x, y, []string{"panel-grip", "source-grip", "debug-title", "problems-title"}):
		return dockDrag{source: dockTools}
	case m.pointerInsideRefs(world, x, y, []string{"statusbar"}):
		for panel, tool := range dockToolsInfo {
			if tool.ref != "" && m.statusButtonHit(world, tool.ref, x, y) {
				return dockDrag{source: dockTools, panel: pencodePanel(panel)}
			}
		}
		for _, row := range m.actions.rows {
			if row.Action.Location == peb.StatusBar && m.statusButtonHit(world, row.Ref, x, y) {
				return dockDrag{}
			}
		}
		return dockDrag{source: dockStatus}
	}
	return dockDrag{}
}

func dockSide(r htmlui.Rect, x, y, limit float32) dockEdge {
	edge := dockCenter
	for i, distance := range [...]float32{x - r.X, r.X + r.Width - x, y - r.Y, r.Y + r.Height - y} {
		if distance < limit {
			edge, limit = dockEdge(i+1), distance
		}
	}
	return edge
}

func (m *workspaceModel) dockBounds(world *module.Content, p dockPane) htmlui.Rect {
	ref := dockRefs[p]
	if p == dockEditor {
		if g := m.editorGroups(); g != nil && g.main.style != "" {
			ref = g.main.ref
		}
	}
	node, _ := world.HTMLNode(m.surface, ref)
	r, _ := node.Bounds()
	return r
}

func (m *workspaceModel) currentDock(world *module.Content, area htmlui.Rect) dockLayout {
	layout := m.dock.layout
	if layout == (dockLayout{}) {
		layout = dockLayout{[2]uint16{2500, 4000}, [3]dockPane{dockTree, dockTools, dockEditor}, [2]dockEdge{dockLeft, dockBottom}}
		body := layout.body(area)
		share := func(size, total float32) uint16 {
			return uint16(max(1000, min(9000, size*dockUnits/(total-dockGap))))
		}
		if !m.sidebarHidden() {
			layout.Share[0] = share(m.dockBounds(world, dockTree).Width, body.Width)
		}
		if m.bottom.active != pencodePanelClosed {
			layout.Share[1] = share(m.dockBounds(world, dockTools).Height, body.Height)
		}
	}
	return layout
}

func (m *workspaceModel) dockDrop(world *module.Content, source dockPane, x, y float32) (dockLayout, htmlui.Rect) {
	area := m.dockBounds(world, dockNone)
	layout := m.currentDock(world, area)
	if !languageRectContains(area, x, y) {
		return dockLayout{}, htmlui.Rect{}
	}
	target := dockNone
	limit := float32(20)
	open := source == dockTools || m.bottom.active != pencodePanelClosed
	if source == dockStatus {
		limit = max(area.Width, area.Height)
		source = dockTools
	}
	edge := dockSide(area, x, y, limit)
	if edge == dockCenter {
		for p := dockTree; p <= dockEditor; p++ {
			if p == source {
				continue
			}
			r := m.dockBounds(world, p)
			if languageRectContains(r, x, y) {
				target = p
				edge = dockSide(r, x, y, min(100, min(r.Width, r.Height)*.28))
				break
			}
		}
		if target == dockNone {
			return dockLayout{}, htmlui.Rect{}
		}
	}
	next := layout.move(source, target, edge)
	if edge != dockCenter {
		body := next.body(m.paneGrid(layout, open, nil, false).cell[dockNone].bounds(area))
		for i, share := range next.Share {
			next.sizeCut(body, i, float32(share), 0, next.parallel())
		}
	}
	grid := m.paneGrid(next, open, nil, false)
	if source == dockTools {
		bar := grid.cell[dockStatus].bounds(area)
		if !open {
			return next, bar
		}
		return next, dockUnion(bar, grid.cell[dockTools].bounds(area))
	}
	return next, grid.cell[source].bounds(area)
}

func dockUnion(a, b htmlui.Rect) htmlui.Rect {
	x, y := min(a.X, b.X), min(a.Y, b.Y)
	return htmlui.Rect{X: x, Y: y, Width: max(a.X+a.Width, b.X+b.Width) - x, Height: max(a.Y+a.Height, b.Y+b.Height) - y}
}

func (m *workspaceModel) updateDockDrag(world *module.Content, state *input.State) bool {
	d := &m.dock
	// Own the release or cancellation frame too, especially Escape (panel-close).
	d.consumeInput = d.drag.active
	p := state.Pointer()
	if d.suppress != "" && (p.Pressed || m.uiKey(state, input.KeyEnter) || m.uiKey(state, input.KeySpace)) {
		d.suppress = ""
	}
	if d.drag.source == dockNone && !p.Pressed {
		return false
	}
	if m.drawer.narrow || m.resize.slideDistance != 0 || m.screen != pencodeWorkspace || m.settingsOpen || m.quickOpen || m.folderSearch.open ||
		m.fileContext.dialog != "" || m.closing.action != pencodeCloseNone || m.market != nil && m.market.open || m.editorDragBlocked() || m.debug.adding ||
		m.uiKey(state, input.KeyEscape) || state.MousePressed(input.MouseRight) || !p.Down && !p.Released {
		changed := d.drag.active
		d.drag, d.preview = dockDrag{}, ""
		return changed
	}
	zoom := max(float32(m.settings.Zoom)/100, .01)
	x, y := p.X/zoom, p.Y/zoom
	px, py := p.PressX/zoom, p.PressY/zoom
	if p.Pressed {
		d.drag = m.dockSource(world, px, py)
	}
	drag := &d.drag
	dx, dy := x-px, y-py
	if drag.source == dockNone || !drag.active && dx*dx+dy*dy < 36 {
		if p.Released {
			d.drag = dockDrag{}
		}
		return false
	}
	drag.active, d.consumeInput = true, true
	d.suppress = dockToolsInfo[drag.panel].ref
	next, rect := m.dockDrop(world, drag.source, x, y)
	if p.Released {
		if next != (dockLayout{}) {
			if drag.panel != pencodePanelClosed && drag.panel != m.bottom.active {
				if drag.panel == pencodePanelSourceControl {
					m.sourceAction("sc-toggle")
				} else {
					m.handleBottomPanelEvent(world, d.suppress, "")
				}
			}
			d.layout = next
			m.commitLayout()
		}
		d.drag, d.preview = dockDrag{}, ""
		return true
	}
	style := ""
	if rect.Width > 0 && rect.Height > 0 {
		// The overlay is positioned inside the root’s 1px border.
		style = languageUnderlineStyle(d.preview, rect.X-1, rect.Y-1, rect.Width, rect.Height)
	}
	changed := drag.position(m, world, x, y, zoom) || style != d.preview
	d.preview = style
	return changed
}

const dockHeader = 32

// Lift the actual pane without changing its layout box. Hit testing and
// the drop preview continue to use the original, untransformed bounds.
func (d *dockDrag) position(m *workspaceModel, world *module.Content, x, y, zoom float32) bool {
	const pad = 5
	var pane htmlui.Rect
	if d.panel == pencodePanelClosed || d.panel == m.bottom.active {
		pane = m.dockBounds(world, d.source)
		if m.bottom.active != pencodePanelClosed {
			switch d.source {
			case dockTools:
				d.companion = dockStatus
			case dockStatus:
				d.companion = dockTools
			}
		}
		if d.companion != dockNone {
			other, _ := world.HTMLNode(m.surface, dockRefs[d.companion])
			box, _ := other.Bounds()
			pane = dockUnion(pane, box)
		}
		d.originX, d.originY = pane.X, pane.Y
	}
	var scale float32
	if pane.Width > 0 && pane.Height > 0 {
		width, height := float32(300), float32(192)
		if d.source == dockStatus || d.companion == dockStatus {
			// Keep the thin strip recognizable in both orientations.
			width, height = min(560, m.viewportWidth/zoom*.6), min(320, m.viewportHeight/zoom*.5)
		}
		scale = min(.65, width/pane.Width, height/pane.Height)
	}
	w := max(156, pane.Width*scale+2*pad)
	h := float32(dockHeader)
	if scale > 0 {
		h += pane.Height*scale + pad
	}
	left := max(4, min(x+14, m.viewportWidth/zoom-w-4))
	top := y + 16
	if top+h > m.viewportHeight/zoom-4 {
		top = max(4, y-h-12)
	}
	d.x, d.y, d.scale, d.inset = left, top, scale, (w-pane.Width*scale)/2
	frame := languageUnderlineStyle(d.frame, 0, 0, w, h)
	changed := frame != d.frame
	d.frame = frame
	return changed
}

// Move the clipping container once, so native controls, scrollable content
// and their clip rectangles all inherit the same translation and scale.
func (m *workspaceModel) syncDockDrag(world *module.Content) bool {
	d := &m.dock.drag
	if !d.active {
		return false
	}
	changed := world.HTMLSetOffset(m.surface, "dock-drag", d.x-1, d.y-1)
	if d.scale == 0 {
		return changed
	}
	changed = d.syncPane(m, world, d.source) || changed
	if d.companion != dockNone {
		changed = d.syncPane(m, world, d.companion) || changed
	}
	return changed
}

func (d *dockDrag) syncPane(m *workspaceModel, world *module.Content, p dockPane) bool {
	node, _ := world.HTMLNode(m.surface, dockRefs[p])
	area, ok := node.ScrollContainer()
	if !ok {
		return false
	}
	parent, ok := world.Get[scene.Parent](area)
	if !ok {
		return false
	}
	origin := world.Ref[scene.UIGlobalTransform](parent.Entity)
	surface := world.Ref[scene.UIGlobalTransform](m.surface)
	if origin == nil || surface == nil {
		return false
	}
	toParent := origin.Matrix.Inv().Mul4(surface.Matrix)
	box, _ := node.Bounds()
	tr := scene.UITransformFromXY(d.x+d.inset+(box.X-d.originX)*d.scale+toParent[12], d.y+dockHeader+(box.Y-d.originY)*d.scale+toParent[13])
	tr.Scale[0], tr.Scale[1] = d.scale, d.scale
	return world.SetIfChanged(area, tr)
}

func (m *workspaceModel) renderDockDrag(view *htmlui.View) {
	d := &m.dock.drag
	setPanelVisible(view, "dock-drag", d.active)
	if !d.active {
		return
	}
	icon, name := "icons/folders.svg", m.tr("文件树")
	switch d.source {
	case dockStatus:
		icon, name = "icons/gripper.svg", m.tr("状态栏")
	case dockEditor:
		icon, name = "icons/code.svg", m.tr("代码编辑器")
		if surface := m.actions.ui.editor; surface != nil {
			name = surface.ui.Title
		} else if file := m.activeFile(); file != nil && !m.sourceState().visible() {
			name = file.Name
		}
	case dockTools:
		panel := d.panel
		if panel == pencodePanelClosed {
			panel = m.bottom.active
		}
		tool := dockToolsInfo[panel]
		icon, name = tool.icon, m.tr(tool.name)
		if panel == pencodePanelExtension && m.actions.ui.panel != nil {
			name = m.actions.ui.panel.ui.Title
		}
	}
	view.Text("dock-drag-name", name)
	view.Attr("dock-drag-icon", "src", m.themedIcon(icon, "icon.foreground"))
	view.Attr("dock-drag", "style", d.frame)
	if d.scale > 0 {
		ref := dockRefs[d.source]
		view.Attr("workspace", "data-lifting", "")
		view.Attr(ref, "data-lifted", "")
		if d.companion != dockNone {
			view.Attr(dockRefs[d.companion], "data-lifted", "")
		}
	}
}
