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
	pencodeResizeSourceChanges
	pencodeResizeSourceRepositories
	pencodeResizeFileHistory
)

const (
	sidebarSlideDuration = 160 * time.Millisecond
	sidebarSlideStep     = 8 * time.Millisecond
	sidebarSlideFrames   = int(sidebarSlideDuration / sidebarSlideStep)
)

type sidebarSlide struct {
	slideStart    time.Time
	slideStyles   [sidebarSlideFrames + 1]string
	slideFrame    int
	slideDistance float32
	slideExtent   float32
}

type pencodeWorkbenchResize struct {
	sidebarSlide
	history, repositories sidebarSlide
	origin, size          float32
	target                pencodeResizeTarget
}

func (target pencodeResizeTarget) region() pencodeRefresh {
	switch target {
	case pencodeResizeNone:
		return 0
	case pencodeResizeSidebar, pencodeResizeBottom:
		return pencodeRefreshLayout
	default:
		return pencodeRefreshSourcePanel
	}
}

func (m *workspaceModel) updateWorkbenchResize(world *module.Content, state *input.State) pencodeRefresh {
	r := &m.resize
	previous := r.target
	if m.screen != pencodeWorkspace || m.settingsOpen || m.quickOpen || m.folderSearch.open || m.fileContext.open || m.fileContext.dialog != "" || m.closing.action != pencodeCloseNone || m.market != nil && m.market.open || m.actions.ui.overlay != nil || m.sourceState().modal() {
		r.target = pencodeResizeNone
		return previous.region()
	}
	p := state.Pointer()
	sidebarHidden := m.sidebarHidden()
	source := m.sourceState()
	sourceVisible := m.bottom.active == pencodePanelSourceControl
	changesVisible := sourceVisible && source.RepositoryError == ""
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
		case changesVisible && m.pointerInsideRefs(world, px, py, []string{"sc-changes-resize"}):
			r.target, r.origin, ref = pencodeResizeSourceChanges, px, "sc-changes"
		case sourceVisible && !source.RepositoriesCollapsed && m.pointerInsideRefs(world, px, py, []string{"sc-repositories-resize"}):
			r.target, r.origin, ref = pencodeResizeSourceRepositories, px, "sc-repositories"
		case sourceVisible && source.history.expanded && m.pointerInsideRefs(world, px, py, []string{"sc-local-resize"}):
			r.target, r.origin, ref = pencodeResizeFileHistory, px, "sc-local-history"
		}
		if r.target != pencodeResizeNone {
			node, _ := world.HTMLNode(m.surface, ref)
			bounds, _ := node.Bounds()
			r.size = bounds.Width
			if r.target == pencodeResizeBottom {
				r.size = bounds.Height
			}
			if r.target == pencodeResizeSidebar || r.target == pencodeResizeBottom {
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
		r.target == pencodeResizeSourceChanges && !changesVisible ||
		r.target == pencodeResizeSourceRepositories && (!sourceVisible || source.RepositoriesCollapsed) ||
		r.target == pencodeResizeFileHistory && (!sourceVisible || !source.history.expanded) {
		r.target = pencodeResizeNone
	}
	if r.target == pencodeResizeNone {
		return previous.region()
	}
	changed := previous != r.target
	workspace, _ := world.HTMLNode(m.surface, "workspace")
	bounds, _ := workspace.Bounds()
	switch r.target {
	case pencodeResizeSidebar:
		changed = resizePaneWidth(&m.sidebarWidthStyle, r.size+x-r.origin, 220, min(bounds.Width*.6, bounds.Width-206)) || changed
	case pencodeResizeBottom:
		limit := max(100, min(bounds.Height*.75, bounds.Height-160))
		height := int(min(max(100, r.size+r.origin-y), limit))
		style := paneSizeStyle(m.bottom.heightStyle, "height:", height, "px;max-height:75%;")
		changed = changed || style != m.bottom.heightStyle
		m.bottom.heightStyle = style
	case pencodeResizeSourceChanges:
		node, _ := world.HTMLNode(m.surface, "sc-main")
		body, _ := node.Bounds()
		changed = resizePaneWidth(&m.sourceChangesWidthStyle, r.size+x-r.origin, 190, body.Width-206) || changed
	case pencodeResizeSourceRepositories:
		node, _ := world.HTMLNode(m.surface, "sc-body")
		body, _ := node.Bounds()
		changed = resizePaneWidth(&source.RepositoriesWidthStyle, r.size+x-r.origin, 120, min(420, body.Width-402)) || changed
	case pencodeResizeFileHistory:
		node, _ := world.HTMLNode(m.surface, "sc-panel")
		panel, _ := node.Bounds()
		changed = resizePaneWidth(&source.HistoryWidthStyle, r.size+x-r.origin, 120, min(420, panel.Width*.4)) || changed
	}
	if !changed && !p.Released {
		return 0
	}
	// Capture the region before clearing a drag completed in one input batch.
	regions := previous.region() | r.target.region()
	if p.Released {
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
	project := m.activeProjectState()
	return project != nil && (project.Loose || project.sidebarCollapsed)
}

func (m *workspaceModel) toggleSidebar() {
	project := m.activeProjectState()
	if project == nil || project.Loose {
		return
	}
	project.sidebarCollapsed = !project.sidebarCollapsed
	r := &m.resize
	if project.sidebarCollapsed {
		r.target = pencodeResizeNone
	}
	width := paneWidth(m.sidebarWidthStyle)
	if width == 0 {
		width = 270
		if m.viewportWidth <= 900*float32(m.settings.Zoom)/100 {
			width = 230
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

func (s *pencodeSourceControl) repositoryPaneWidth(body float32) float32 {
	width := paneWidth(s.RepositoriesWidthStyle)
	if width == 0 {
		width = body * .24
	}
	return max(120, min(width, 420, body-402))
}

// The collapsed rail has no expanded bounds. Match the responsive widths
// against the containing column, including any saved divider position.
func (m *workspaceModel) toggleSourceSlide(target pencodeResizeTarget) {
	if m.fontResources == nil || m.bottom.active != pencodePanelSourceControl {
		return
	}
	s, r := m.sourceState(), &m.resize
	if r.target == target {
		r.target = pencodeResizeNone
	}
	if target == pencodeResizeFileHistory {
		node, _ := m.fontResources.HTMLNode(m.surface, "sc-panel")
		panel, _ := node.Bounds()
		width := min(paneWidth(s.HistoryWidthStyle), panel.Width*.4)
		if width == 0 {
			width = min(260, panel.Width*.25)
		}
		r.history.begin(m, !s.history.expanded, max(120, width), s.HistoryWidthStyle)
	} else {
		node, _ := m.fontResources.HTMLNode(m.surface, "sc-body")
		body, _ := node.Bounds()
		r.repositories.begin(m, s.RepositoriesCollapsed, s.repositoryPaneWidth(body.Width), s.RepositoriesWidthStyle)
	}
}

func (r *sidebarSlide) begin(m *workspaceModel, collapsed bool, width float32, style string) {
	if m.fontResources == nil || m.app == nil || m.app.WakeAt == nil {
		return
	}
	// Frame zero is fully open. Reverse from the last displayed frame.
	if r.slideDistance == 0 {
		r.slideDistance = width - 36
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
	r.slideExtent = 36 + r.slideDistance + float32(gap-offset)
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
		r.slideExtent = 36
		if !collapsed {
			r.slideExtent += r.slideDistance + 6
		}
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
	if r.slideDistance != 0 && r.advance(m.app, now, m.sidebarHidden(), m.sidebarWidthStyle) {
		m.refreshRegion(world, pencodeRefreshLayout)
	}
	if r.history.slideDistance == 0 && r.repositories.slideDistance == 0 {
		return
	}
	if m.bottom.active != pencodePanelSourceControl {
		r.history.slideDistance, r.repositories.slideDistance = 0, 0
		return
	}
	s := m.sourceState()
	if r.history.slideDistance != 0 {
		m.updateSourceSlide(world, now, &r.history, "sc-local-history", !s.history.expanded, s.HistoryWidthStyle)
		if r.repositories.slideDistance != 0 {
			// The repository percentage is relative to the space left by history.
			node, _ := world.HTMLNode(m.surface, "sc-panel")
			panel, _ := node.Bounds()
			r.repositories.slideDistance = s.repositoryPaneWidth(panel.Width-r.history.slideExtent) - 36
		}
	}
	if r.repositories.slideDistance != 0 {
		m.updateSourceSlide(world, now, &r.repositories, "sc-repositories", s.RepositoriesCollapsed, s.RepositoriesWidthStyle)
	}
}

func (m *workspaceModel) updateSourceSlide(world *module.Content, now time.Time, r *sidebarSlide, id string, collapsed bool, width string) {
	if !r.advance(m.app, now, collapsed, width) {
		return
	}
	if r.slideDistance == 0 {
		m.refreshRegion(world, pencodeRefreshSourcePanel)
		return
	}
	// Only the endpoints need to reconcile the lists and resize handles.
	node, _ := world.HTMLNode(m.surface, id)
	node.SetAttribute("style", r.style(width))
	m.app.RequestRender()
}

func (m *workspaceModel) renderSidebar(view *htmlui.View) {
	project := m.activeProjectState()
	hidden := m.sidebarHidden()
	sliding := m.resize.slideDistance > 0
	setPanelVisible(view, "sidebar-collapsed", project != nil && !project.Loose && project.sidebarCollapsed && !sliding)
	setPanelVisible(view, "sidebar", !hidden || sliding)
	setPanelVisible(view, "sidebar-resize", !hidden && !sliding)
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
	if m.bottom.heightStyle != "" {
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
