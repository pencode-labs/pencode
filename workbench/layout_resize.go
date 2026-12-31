package workbench

import (
	"strconv"
	"strings"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	htmlui "github.com/onix-engine/onix/ui/html"
)

type pencodeResizeTarget uint8

const (
	pencodeResizeNone pencodeResizeTarget = iota
	pencodeResizeSidebar
	pencodeResizeBottom
	pencodeResizeDebugStack
	pencodeResizeDebugOutput
	pencodeResizeSourceChanges
	pencodeResizeSourceRepositories
)

const (
	sourceRailWidth      = 36
	sidebarSlideDuration = 160 * time.Millisecond
	sidebarSlideStep     = 8 * time.Millisecond
	sidebarSlideFrames   = int(sidebarSlideDuration / sidebarSlideStep)
)

type sidebarSlide struct {
	slideStart    time.Time
	slideStyles   [sidebarSlideFrames + 1]string
	slideFrame    int
	slideDistance float32
}

type pencodeWorkbenchResize struct {
	sidebarSlide
	repositories sidebarSlide
	origin, size float32
	target       pencodeResizeTarget
}

func (target pencodeResizeTarget) region() pencodeRefresh {
	switch target {
	case pencodeResizeNone:
		return 0
	case pencodeResizeSidebar, pencodeResizeBottom, pencodeResizeDebugStack, pencodeResizeDebugOutput:
		return pencodeRefreshLayout
	default:
		return pencodeRefreshSourcePanel
	}
}

func (m *workspaceModel) updateWorkbenchResize(world *module.Content, state *input.State) pencodeRefresh {
	r := &m.resize
	previous := r.target
	if m.drawer.narrow || m.screen != pencodeWorkspace || m.settingsOpen || m.quickOpen || m.folderSearch.open || m.fileContext.open || m.fileContext.dialog != "" || m.closing.action != pencodeCloseNone || m.market != nil && m.market.open || m.actions.ui.overlay != nil || m.sourceState().modal() {
		r.target = pencodeResizeNone
		return previous.region()
	}
	p := state.Pointer()
	sidebarHidden := m.sidebarHidden()
	source := m.sourceState()
	sourceVisible := m.bottom.active == pencodePanelSourceControl
	debugVisible := m.bottom.active == pencodePanelDebug && !m.debug.adding
	changesVisible := sourceVisible && source.RepositoryError == "" && !source.history.expanded && !source.changesOnly && source.splitChanges()
	zoom := max(float32(m.settings.Zoom)/100, .01)
	x, y := p.X/zoom, p.Y/zoom
	if p.Pressed {
		r.target = pencodeResizeNone
		px, py := p.PressX/zoom, p.PressY/zoom
		ref := ""
		switch {
		case !sidebarHidden && m.pointerInsideRefs(world, px, py, []string{"sidebar-resize"}):
			r.target, r.origin, ref = pencodeResizeSidebar, px, "sidebar"
		case m.bottom.active != pencodePanelClosed && m.pointerInsideRefs(world, px, py, []string{"panel-resize"}):
			r.target, r.origin, ref = pencodeResizeBottom, py, "bottom-panel"
		case debugVisible && m.pointerInsideRefs(world, px, py, []string{"debug-stack-resize"}):
			r.target, r.origin, ref = pencodeResizeDebugStack, px, "debug-stack"
		case debugVisible && m.pointerInsideRefs(world, px, py, []string{"debug-output-resize"}):
			r.target, r.origin, ref = pencodeResizeDebugOutput, px, "debug-output"
		case changesVisible && m.pointerInsideRefs(world, px, py, []string{"sc-changes-resize"}):
			r.target, r.origin, ref = pencodeResizeSourceChanges, px, "sc-changes"
		case sourceVisible && !source.RepositoriesCollapsed && m.pointerInsideRefs(world, px, py, []string{"sc-repositories-resize"}):
			r.target, r.origin, ref = pencodeResizeSourceRepositories, px, "sc-repositories"
		}
		if r.target != pencodeResizeNone {
			node, _ := world.HTMLNode(m.surface, ref)
			bounds, _ := node.Bounds()
			r.size = bounds.Width
			if r.target == pencodeResizeBottom {
				r.size = bounds.Height
			}
			if r.target == pencodeResizeSidebar || r.target == pencodeResizeBottom {
				if m.docked() {
					cut := m.dockGrid().cut[r.target]
					r.size, r.origin = float32(m.dock.layout.Share[cut]), px
					if m.dock.layout.Edge[cut].vertical() {
						r.origin = py
					}
				}
				for _, surface := range m.actions.ui.surfaces {
					if surface.visible {
						for _, output := range surface.terminals {
							output.paint.capture(world)
						}
					}
				}
			}
		}
	}
	if !p.Down && !p.Released ||
		r.target == pencodeResizeSidebar && sidebarHidden ||
		r.target == pencodeResizeBottom && m.bottom.active == pencodePanelClosed ||
		(r.target == pencodeResizeDebugStack || r.target == pencodeResizeDebugOutput) && !debugVisible ||
		r.target == pencodeResizeSourceChanges && !changesVisible ||
		r.target == pencodeResizeSourceRepositories && (!sourceVisible || source.RepositoriesCollapsed) {
		r.target = pencodeResizeNone
	}
	if r.target == pencodeResizeNone {
		return previous.region()
	}
	changed := previous != r.target
	workspace, _ := world.HTMLNode(m.surface, "workspace")
	bounds, _ := workspace.Bounds()
	switch r.target {
	case pencodeResizeSidebar, pencodeResizeBottom:
		if m.docked() {
			changed = m.resizeDock(bounds, x, y) || changed
			break
		}
		if r.target == pencodeResizeSidebar {
			node, _ := world.HTMLNode(m.surface, "sidebar")
			sidebar, _ := node.Bounds()
			width := bounds.X + bounds.Width - sidebar.X
			changed = resizePaneWidth(&m.sidebarWidthStyle, r.size+x-r.origin, 220, min(width*.6, width-206)) || changed
			break
		}
		limit := max(100, min(bounds.Height*.75, bounds.Height-160))
		height := int(min(max(100, r.size+r.origin-y), limit))
		style := paneSizeStyle(m.bottom.heightStyle, "height:", height, "px;max-height:75%;")
		changed = changed || style != m.bottom.heightStyle
		m.bottom.heightStyle = style
	case pencodeResizeDebugStack, pencodeResizeDebugOutput:
		style, other, width := &m.debug.stackStyle, "debug-output", r.size+x-r.origin
		if r.target == pencodeResizeDebugOutput {
			style, other, width = &m.debug.outputStyle, "debug-stack", r.size+r.origin-x
		}
		columns, _ := world.HTMLNode(m.surface, "debug-columns")
		body, _ := columns.Bounds()
		sibling, _ := world.HTMLNode(m.surface, other)
		fixed, _ := sibling.Bounds()
		if body.Width > 0 {
			// Keep the opposite pane fixed and reserve space for variables and both handles.
			minimum := min(float32(160), body.Width*.22)
			width = max(minimum, min(width, body.Width-fixed.Width-minimum-12))
			var buffer [32]byte
			next := strconv.AppendFloat(append(buffer[:0], "width:"...), float64(100*width/body.Width), 'f', 2, 32)
			next = append(next, '%', ';')
			if *style != string(next) {
				*style, changed = string(next), true
			}
		}
	case pencodeResizeSourceChanges:
		node, _ := world.HTMLNode(m.surface, "sc-main")
		body, _ := node.Bounds()
		changed = resizePaneWidth(&m.sourceChangesWidthStyle, r.size+x-r.origin, 190, body.Width-206) || changed
	case pencodeResizeSourceRepositories:
		node, _ := world.HTMLNode(m.surface, "sc-body")
		body, _ := node.Bounds()
		changed = resizePaneWidth(&source.RepositoriesWidthStyle, r.size+x-r.origin, 120, min(420, body.Width-402)) || changed
	}
	if !changed && !p.Released {
		return 0
	}
	// Capture the region before clearing a drag completed in one input batch.
	regions := previous.region() | r.target.region()
	if p.Released {
		m.commitLayout()
		r.target = pencodeResizeNone
	}
	return regions
}

func resizePaneWidth(style *string, width, minimum, maximum float32) bool {
	next := paneSizeStyle(*style, "width:", int(max(minimum, min(width, maximum))), "px;")
	changed := *style != next
	*style = next
	return changed
}

// Reuse the string on stationary frames; changing a dimension allocates once.
func paneSizeStyle(previous, property string, size int, suffix string) string {
	var buffer [80]byte
	b := append(buffer[:0], property...)
	b = strconv.AppendInt(b, int64(size), 10)
	b = append(b, suffix...)
	if previous == string(b) {
		return previous
	}
	return string(b)
}

func (m *workspaceModel) sidebarHidden() bool {
	if m.drawer.narrow {
		return !m.drawer.open || m.drawer.tools
	}
	project := m.activeProjectState()
	return project != nil && (project.Loose || project.sidebarCollapsed)
}

func (m *workspaceModel) toggleSidebar() {
	if m.drawer.narrow {
		open := m.sidebarHidden()
		m.drawer.tools = false
		m.setDrawer(open)
		return
	}
	project := m.activeProjectState()
	if project == nil || project.Loose {
		return
	}
	project.sidebarCollapsed = !project.sidebarCollapsed
	m.commitLayout()
	r := &m.resize
	if project.sidebarCollapsed {
		r.target = pencodeResizeNone
	}
	if m.docked() {
		return
	}
	width := paneWidth(m.sidebarWidthStyle)
	if width == 0 {
		width = 270
		if m.viewportWidth <= 900*float32(m.settings.Zoom)/100 {
			width = 220
		}
	}
	r.sidebarSlide.begin(m, project.sidebarCollapsed, width, m.sidebarWidthStyle)
}

func paneWidth(style string) float32 {
	_, value, ok := strings.Cut(style, ":")
	if !ok {
		return 0
	}
	width, _ := strconv.Atoi(strings.TrimSuffix(value, "px;"))
	return float32(width)
}

func (m *workspaceModel) toggleRepositorySlide() {
	if m.fontResources == nil || m.bottom.active != pencodePanelSourceControl {
		return
	}
	s, r := m.sourceState(), &m.resize
	if r.target == pencodeResizeSourceRepositories {
		r.target = pencodeResizeNone
	}
	node, _ := m.fontResources.HTMLNode(m.surface, "sc-body")
	body, _ := node.Bounds()
	width := paneWidth(s.RepositoriesWidthStyle)
	if width == 0 {
		width = 190
	}
	distance := max(120, min(width, 420, body.Width-402)) - sourceRailWidth
	r.repositories.begin(m, s.RepositoriesCollapsed, distance, s.RepositoriesWidthStyle)
}

func (r *sidebarSlide) begin(m *workspaceModel, collapsed bool, distance float32, style string) {
	if m.fontResources == nil || m.app == nil || m.app.WakeAt == nil {
		return
	}
	// Frame zero is fully open. Reverse from the last displayed frame.
	if r.slideDistance == 0 {
		r.slideDistance = distance
		r.slideFrame = 0
		if !collapsed {
			r.slideFrame = sidebarSlideFrames
		}
		r.setSlideStyle(style)
	}
	progress := r.slideFrame
	if !collapsed {
		progress = sidebarSlideFrames - progress
	}
	now := time.Now()
	r.slideStart = now.Add(-time.Duration(progress) * sidebarSlideStep)
	m.app.WakeAt(now)
}

// Slide the intact pane and its resize gap without reflowing rows. Both
// directions share the same eased positions and cached styles.
func (r *sidebarSlide) setSlideStyle(width string) {
	t := float32(r.slideFrame) / float32(sidebarSlideFrames)
	t = t * t * (3 - 2*t)
	offset := int(r.slideDistance*t + .5)
	gap := int(6*(1-t) + .5)
	style := &r.slideStyles[r.slideFrame]
	*style = paneSizeStyle(*style, "margin:0 "+strconv.Itoa(gap)+"px 0 ", -offset, "px;"+width)
}

func (r *sidebarSlide) style(width string) string {
	if r.slideDistance != 0 {
		return r.slideStyles[r.slideFrame]
	}
	return width
}

func (r *sidebarSlide) advance(app *module.Host, now time.Time, collapsed bool, width string) bool {
	elapsed := now.Sub(r.slideStart)
	if elapsed >= sidebarSlideDuration {
		r.slideDistance = 0
		return true
	}
	frame := int(max(0, elapsed) / sidebarSlideStep)
	app.WakeAt(r.slideStart.Add(time.Duration(frame+1) * sidebarSlideStep))
	if !collapsed {
		frame = sidebarSlideFrames - frame
	}
	if frame == r.slideFrame {
		return false
	}
	r.slideFrame = frame
	r.setSlideStyle(width)
	return true
}

func (m *workspaceModel) updateSidebarSlide(world *module.Content, now time.Time) {
	r := &m.resize
	if r.slideDistance != 0 {
		hidden, style := m.sidebarHidden(), m.sidebarWidthStyle
		if m.drawer.narrow {
			hidden, style = !m.drawer.open, ""
		}
		if r.advance(m.app, now, hidden, style) {
			m.refreshRegion(world, pencodeRefreshLayout)
		}
	}
	slide := &r.repositories
	if slide.slideDistance == 0 {
		return
	}
	if m.bottom.active != pencodePanelSourceControl {
		slide.slideDistance = 0
		return
	}
	s := m.sourceState()
	if !slide.advance(m.app, now, s.RepositoriesCollapsed, s.RepositoriesWidthStyle) {
		return
	}
	if slide.slideDistance == 0 {
		m.refreshRegion(world, pencodeRefreshSourcePanel)
		return
	}
	// Only the endpoints need to reconcile the lists and resize handles.
	node, _ := world.HTMLNode(m.surface, "sc-repositories")
	node.SetAttribute("style", slide.style(s.RepositoriesWidthStyle))
	m.app.RequestRender()
}

func (m *workspaceModel) renderActivityBar(view *htmlui.View) {
	project := m.activeProjectState()
	visible := project != nil && !project.Loose
	setPanelVisible(view, "activity-bar", visible && !m.drawer.narrow)
	if m.drawer.narrow {
		setPanelVisible(view, "drawer-file-tree", visible)
		setPanelVisible(view, "drawer-code-graph", visible)
	}
	if !visible {
		return
	}
	button := func(ref, icon, source, attr string, active bool) {
		color := "activityBar.inactiveForeground"
		if active {
			color = "activityBar.foreground"
		}
		view.Event(ref, htmlui.EventClick)
		view.Attr(ref, attr, boolAttribute(active))
		view.Attr(icon, "src", m.themedIcon(source, color))
	}
	tree, graph := !m.sidebarHidden(), project.sourceControl.Active == "code-graph"
	if m.drawer.narrow {
		button("drawer-file-tree", "drawer-file-tree-icon", "icons/folders.svg", "aria-expanded", tree && !m.quickOpen)
		button("drawer-code-graph", "drawer-code-graph-icon", "icons/code-graph.svg", "aria-pressed", graph)
		return
	}
	button("code-graph", "code-graph-icon", "icons/code-graph.svg", "aria-pressed", graph)
}

func (m *workspaceModel) renderSidebar(view *htmlui.View) {
	hidden := m.sidebarHidden()
	sliding := m.resize.slideDistance > 0
	narrow := m.drawer.narrow
	visible := m.drawer.open || sliding
	setPanelVisible(view, "navigation", !narrow || visible)
	setPanelVisible(view, "drawer-shade", narrow && visible)
	setPanelVisible(view, "drawer-actions", narrow && m.drawer.tools)
	setPanelVisible(view, "sidebar-group", !narrow || !m.drawer.tools)
	if m.drawer.narrow {
		setPanelVisible(view, "sidebar", !m.drawer.tools)
		setPanelVisible(view, "sidebar-resize", false)
		view.RemoveAttr("sidebar", "style")
		if sliding {
			view.Attr("navigation", "style", m.resize.style(""))
		} else {
			view.RemoveAttr("navigation", "style")
		}
		return
	}
	setPanelVisible(view, "sidebar", !hidden || sliding)
	setPanelVisible(view, "sidebar-resize", !hidden && !sliding)
	if m.docked() {
		return
	}
	class, style := "pencode-workspace", m.resize.style(m.sidebarWidthStyle)
	if sliding {
		class = "pencode-workspace sidebar-sliding"
	}
	view.Attr("workspace", "class", class)
	if style == "" {
		view.RemoveAttr("sidebar", "style")
	} else {
		view.Attr("sidebar", "style", style)
	}
}

func (m *workspaceModel) renderWorkbenchResize(view *htmlui.View) {
	m.renderSidebar(view)
	setPanelVisible(view, "dock-preview", m.dock.preview != "")
	if m.dock.preview != "" {
		view.Attr("dock-preview", "style", m.dock.preview)
	}
	setPanelVisible(view, "dock-reset", m.docked() || m.editorGroups() != nil)
	if m.docked() {
		m.renderDock(view)
	} else {
		if m.bottom.heightStyle != "" && !m.drawer.narrow {
			view.Attr("bottom-panel", "style", m.bottom.heightStyle)
		}
		sidebar, bottom := "pencode-sidebar-resize", "pencode-panel-resize"
		switch m.resize.target {
		case pencodeResizeSidebar:
			sidebar = "pencode-sidebar-resize resizing"
		case pencodeResizeBottom:
			bottom = "pencode-panel-resize resizing"
		}
		view.Attr("sidebar-resize", "class", sidebar)
		view.Attr("panel-resize", "class", bottom)
	}
	m.renderDockDrag(view)
	if m.bottom.active == pencodePanelDebug && !m.drawer.narrow {
		view.Attr("debug-stack", "style", m.debug.stackStyle)
		view.Attr("debug-output", "style", m.debug.outputStyle)
		for _, handle := range [...]struct {
			ref    string
			target pencodeResizeTarget
		}{{"debug-stack-resize", pencodeResizeDebugStack}, {"debug-output-resize", pencodeResizeDebugOutput}} {
			class := "pencode-sidebar-resize"
			if m.resize.target == handle.target {
				class += " resizing"
			}
			view.Attr(handle.ref, "class", class)
		}
	}
}
