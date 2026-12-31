package workbench

import (
	"strings"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	htmlui "github.com/onix-engine/onix/ui/html"
)

const narrowWidth = 768

// Drawer visibility is local to the window. Never save it as the project's
// desktop sidebar preference, even when the window is resized while open.
type workbenchDrawer struct {
	narrow, open, tools bool
}

func (m *workspaceModel) syncDrawer(world *module.Content, width float32) {
	narrow := width < narrowWidth
	if narrow == m.drawer.narrow {
		return
	}
	m.drawer = workbenchDrawer{narrow: narrow, open: narrow && m.quickOpen}
	m.resize.target, m.resize.slideDistance, m.resize.repositories.slideDistance = pencodeResizeNone, 0, 0
	markPencodeRootDirtyByModel(world, m)
}

func (m *workspaceModel) setDrawer(open bool) {
	d := &m.drawer
	if !d.narrow || d.open == open {
		return
	}
	d.open = open
	m.fullRefresh = true
	if project := m.activeProjectState(); open && (project == nil || project.Loose) {
		d.tools = true
	}
	width := m.viewportWidth * 100 / float32(m.settings.Zoom)
	m.resize.sidebarSlide.begin(m, !open, min(380, width-44), "")
}

func (m *workspaceModel) showEditor() {
	m.setDrawer(false)
	if m.drawer.narrow && m.bottom.active != pencodePanelClosed {
		m.bottom.active = pencodePanelClosed
		m.fullRefresh = true
	}
}

func (m *workspaceModel) updateDrawer(world *module.Content, state *input.State) bool {
	if !m.drawer.narrow || m.screen != pencodeWorkspace {
		return false
	}
	p := state.Pointer()
	if !p.Released && !state.KeyPressed(input.KeyEscape) {
		return false
	}
	if m.settingsOpen || m.projectMenu.open || m.folderSearch.open || m.fileContext.open || m.fileContext.dialog != "" ||
		m.closing.action != pencodeCloseNone || m.market != nil && m.market.open || m.actions.ui.overlay != nil ||
		m.session != nil && m.session.connection != nil && m.session.connection.open || m.sourceState().modal() {
		return false
	}
	if m.drawer.open && !m.quickOpen && m.uiKey(state, input.KeyEscape) {
		m.setDrawer(false)
		return true
	}
	if p.Device != input.PointerDeviceTouch || !p.Released {
		return false
	}
	scale := float32(m.settings.Zoom) / 100
	dx, dy := p.X-p.PressX, p.Y-p.PressY
	if max(dx, -dx) < max(44*scale, 2*max(dy, -dy)) {
		return false
	}
	if m.drawer.open {
		if dx >= 0 || p.PressY < 44*scale {
			return false
		}
		if m.quickOpen {
			m.closeQuickOpen(world)
		}
	} else if dx <= 0 || p.PressX > 28*scale {
		return false
	}
	m.setDrawer(!m.drawer.open)
	return true
}

// Reuse the existing commands, including the remote and extension handlers.
func (m *workspaceModel) drawerEvent(c *module.ContentEventContext[appProps, appState]) bool {
	if !m.drawer.narrow {
		return false
	}
	switch c.Ref {
	case "drawer-toggle", "drawer-shade", "sidebar-collapse":
		if m.quickOpen {
			m.closeQuickOpen(c.World)
		}
		m.setDrawer(c.Ref == "drawer-toggle" && !m.drawer.open)
	case "drawer-file-tree", "drawer-tools":
		if m.quickOpen {
			m.closeQuickOpen(c.World)
		}
		m.drawer.tools = c.Ref == "drawer-tools"
		m.setDrawer(true)
	case "drawer-find", "drawer-search":
		m.openQuickOpen()
	default:
		ref, ok := strings.CutPrefix(c.Ref, "drawer-")
		if !ok {
			return false
		}
		if m.quickOpen {
			m.closeQuickOpen(c.World)
		}
		if ref == "code-graph" {
			m.showEditor()
		} else {
			m.setDrawer(false)
		}
		c.Ref, c.Event.ID = ref, ref
		return false
	}
	return true
}

var drawerButtons = [...]struct{ ref, icon, source string }{
	{"drawer-toggle", "drawer-toggle-icon", "icons/menu.svg"},
	{"sidebar-collapse", "sidebar-collapse-icon", "icons/chevron-right.svg"},
	{"drawer-find", "drawer-find-icon", "icons/search.svg"},
	{"drawer-search", "drawer-search-icon", "icons/search.svg"},
	{"drawer-status-source-control", "drawer-status-source-control-icon", "icons/git-branch.svg"},
	{"drawer-status-terminal", "drawer-status-terminal-icon", "icons/terminal.svg"},
	{"drawer-status-debug", "drawer-status-debug-icon", "icons/debug-start.svg"},
	{"drawer-tools", "drawer-tools-icon", "icons/ellipsis.svg"},
	{"drawer-panel-close", "drawer-panel-close-icon", "icons/code.svg"},
	{"drawer-status-problems", "drawer-status-problems-icon", "icons/warning.svg"},
	{"drawer-status-output", "drawer-status-output-icon", "icons/list.svg"},
	{"drawer-status-ports", "drawer-status-ports-icon", "icons/globe.svg"},
	{"drawer-connection-open", "drawer-connection-open-icon", "icons/remote.svg"},
	{"drawer-open-marketplace", "drawer-open-marketplace-icon", "icons/extensions.svg"},
	{"drawer-open-settings", "drawer-open-settings-icon", "icons/settings.svg"},
}

func (m *workspaceModel) renderDrawer(view *htmlui.View) {
	if !m.drawer.narrow {
		return
	}
	view.Attr("root", "data-narrow", "")
	if m.screen != pencodeWorkspace {
		return
	}
	tools := m.drawer.tools && !m.quickOpen
	for _, b := range drawerButtons {
		view.Event(b.ref, htmlui.EventClick)
		color := "icon.foreground"
		if b.ref == "drawer-search" && m.quickOpen || b.ref == "drawer-tools" && tools {
			color = "activityBar.foreground"
		}
		view.Attr(b.icon, "src", m.themedIcon(b.source, color))
	}
	view.Event("drawer-shade", htmlui.EventClick)
	view.Attr("drawer-toggle", "aria-expanded", boolAttribute(m.drawer.open))
	view.Attr("drawer-tools", "aria-pressed", boolAttribute(tools))
	view.Attr("drawer-panel-close", "aria-pressed", boolAttribute(m.bottom.active == pencodePanelClosed))
	view.Attr("drawer-status-problems", "aria-pressed", boolAttribute(m.bottom.active == pencodePanelProblems))
	view.Attr("drawer-status-output", "aria-pressed", boolAttribute(m.bottom.active == pencodePanelOutput))
	view.Attr("drawer-status-ports", "aria-pressed", boolAttribute(m.bottom.active == pencodePanelPorts))
	setPanelVisible(view, "drawer-status-ports", m.remoteWorkspace())
	setPanelVisible(view, "drawer-find", !m.quickOpen)
	setPanelVisible(view, "project-switcher", !m.quickOpen)
	setPanelVisible(view, "open-quick-search", m.quickOpen)
	setPanelVisible(view, "quick-anchor", m.quickOpen)
	view.Attr("drawer-search", "aria-pressed", boolAttribute(m.quickOpen))
	setPanelVisible(view, "editor-panel", m.bottom.active == pencodePanelClosed)
}

func (m *workspaceModel) treeRowHeight() int {
	if m.drawer.narrow {
		return 44
	}
	return pencodeTreeRowHeight
}

func (m *workspaceModel) treeIndent(depth int) int {
	if m.drawer.narrow {
		return min(depth, 4) * 8
	}
	return depth * 16
}
