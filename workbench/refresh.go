package workbench

import (
	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/module"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/peb"
)

type pencodeRefresh uint16

const (
	pencodeRefreshEditor pencodeRefresh = 1 << iota
	pencodeRefreshTerminal
	pencodeRefreshOutput
	pencodeRefreshSelection
	pencodeRefreshSourcePanel
	pencodeRefreshSave
	pencodeRefreshGit
	pencodeRefreshFolderSearch
	pencodeRefreshLayout
	pencodeRefreshCodeGraph
	pencodeRefreshGraphPicker
)

func (m *workspaceModel) refreshRegion(world *module.Content, region pencodeRefresh) {
	if !m.fullRefresh {
		m.refresh |= region
	}
	markPencodeComponentDirty(world, m)
}

// Structural changes take precedence over all queued binding patches.
func (m *workspaceModel) patchWorkbench(c module.ContentRenderContext[appProps, appState], view *htmlui.View) bool {
	regions, full := m.refresh, m.fullRefresh
	m.refresh, m.fullRefresh = 0, false
	previous := m.selectionPrevious
	m.selectionPrevious = ""
	if full || regions == 0 || c.Props.Screen != pencodeWorkspace {
		return false
	}
	if regions&(pencodeRefreshSelection|pencodeRefreshLayout) != 0 {
		if g := m.editorGroups(); g != nil && g.main.style != "" {
			return false
		}
	}
	if regions&pencodeRefreshEditor != 0 {
		if !m.textEditorActive() || m.findOpen || m.quickOpen || m.settingsOpen || m.languageUI.hover.open || m.languageUI.contextOpen || m.languages != nil && m.languages.panel.open {
			return false
		}
		renderPencodeHighlight(m)
		m.renderTextEditorPageState(view)
		if regions&pencodeRefreshSelection != 0 {
			m.renderEditorHeader(view, m.activeFile())
			for entity, access := range c.World.Query[htmlui.Component[treeProps, treeRowState]]() {
				row := access.Ref()
				props := row.Props
				if props.Model == m && props.Project == m.activeProjectState() && (row.State.selected || props.Path == previous || props.Path == m.activePath) {
					c.World.UpdateState[treeProps, treeRowState](entity, func(*treeRowState) {})
				}
			}
		}
		m.renderStatusDetails(view)
	}
	if regions&(pencodeRefreshEditor|pencodeRefreshSave) != 0 {
		view.Text("launcher-status", m.status)
	}
	if regions&(pencodeRefreshEditor|pencodeRefreshSave|pencodeRefreshGit) != 0 {
		for entity, access := range c.World.Query[htmlui.Component[tabProps, struct{}]]() {
			props := access.Ref().Props
			if props.Model != m || props.Project == nil {
				continue
			}
			if regions&pencodeRefreshGit != 0 {
				props.Decoration.git = props.Project.treeGit.names[props.Path]
			}
			if file := props.Project.Files[props.Path]; file != nil {
				props.Dirty, props.Preview = file.Dirty, file.Preview
			}
			if regions&pencodeRefreshSelection != 0 {
				props.Active = props.Project == m.activeProjectState() && props.Path == m.activePath
			}
			if props != access.Ref().Props {
				c.World.Mut[htmlui.Component[tabProps, struct{}]](entity).Props = props
				c.World.UpdateState[tabProps, struct{}](entity, func(*struct{}) {})
			}
		}
	}
	if regions&pencodeRefreshGit != 0 {
		m.renderSourceStatus(view)
		for entity, access := range c.World.Query[htmlui.Component[treeProps, treeRowState]]() {
			props := access.Ref().Props
			if props.Model != m || props.Project == nil {
				continue
			}
			if status := props.Project.treeGit.names[props.Path]; props.Decoration.git != status {
				props.Decoration.git = status
				c.World.Mut[htmlui.Component[treeProps, treeRowState]](entity).Props = props
				c.World.UpdateState[treeProps, treeRowState](entity, func(*treeRowState) {})
			}
		}
	}
	if regions&pencodeRefreshTerminal != 0 && m.bottom.active == pencodePanelTerminal {
		m.prepareTerminalView()
		view.Text("terminal-content", m.terminalView.value)
	}
	if regions&pencodeRefreshOutput != 0 && m.bottom.active == pencodePanelOutput {
		count := len(m.bottom.options)
		m.syncOutput()
		if count != len(m.bottom.options) {
			return false
		}
		m.renderOutput(view)
	}
	if regions&pencodeRefreshSourcePanel != 0 && m.bottom.active == pencodePanelSourceControl {
		s := m.sourceState()
		m.renderSourceControl(&s.panelView)
		view.Keyed("source-pane", s.panelView.nodes())
		s.RenderRevision++
	}
	if regions&pencodeRefreshCodeGraph != 0 {
		s := m.sourceState()
		if tab := s.activeTab(); tab != nil && tab.graph != nil {
			s.view.reset()
			m.renderSourceTabs(&s.view)
			view.Keyed("source-content", s.view.nodes())
			s.RenderRevision++
		}
	}
	if regions&pencodeRefreshGraphPicker != 0 {
		s := m.sourceState()
		m.renderSourceOverlay(view, s)
		s.RenderRevision++
	}
	if regions&pencodeRefreshFolderSearch != 0 && m.folderSearch.open {
		m.renderFolderSearchBindings(view)
	}
	if regions&pencodeRefreshLayout != 0 {
		m.renderWorkbenchResize(view)
	}
	view.PatchBindings()
	return true
}

// Keep the generic query out of the high-frequency callers.
func markPencodeComponentDirty(world *module.Content, m *workspaceModel) {
	if world == nil || m == nil {
		return
	}
	if m.root == 0 || !world.IsAlive(m.root) {
		for entity, access := range world.Query[htmlui.Component[appProps, appState]]() {
			if access.Get().Props.Model == m {
				m.root = entity
				break
			}
		}
	}
	if m.root != ecs.Entity(0) {
		_ = world.UpdateState[appProps, appState](m.root, func(s *appState) { s.Revision++ })
	}
	if m.app != nil {
		m.app.RequestRender()
	}
}

// A cached ordinary-file selection changes bindings, not workbench structure.
type pencodeSelectionSnapshot struct {
	project  *pencodeProject
	path     string
	name     string
	revision uint64
	tabs     int
	valid    bool
}

func (m *workspaceModel) selectionSnapshot() pencodeSelectionSnapshot {
	p := m.activeProjectState()
	valid := p != nil && m.textEditorActive() && m.activeFile() != nil && !m.activeFile().editorSplit && m.actions.ui.editor == nil && !m.findOpen && !m.quickOpen && !m.settingsOpen && !m.languageUI.hover.open && !m.languageUI.contextOpen && !m.fileContext.open && m.fileContext.dialog == "" && !m.tabContext.open
	if !valid {
		return pencodeSelectionSnapshot{}
	}
	return pencodeSelectionSnapshot{project: p, path: m.activePath, name: m.activeFile().Name, revision: p.tree.revision, tabs: len(p.Tabs), valid: true}
}
func (m *workspaceModel) refreshFileSelection(before pencodeSelectionSnapshot) {
	after := m.selectionSnapshot()
	if !before.valid || !after.valid || before.project != after.project || before.revision != after.revision || before.tabs != after.tabs {
		markPencodeRootDirtyByModel(m.fontResources, m)
		return
	}
	for _, action := range m.actions.snapshot {
		if action.Location == peb.OpenWith && (editorMatch(&action, before.name) > 0) != (editorMatch(&action, after.name) > 0) {
			markPencodeRootDirtyByModel(m.fontResources, m)
			return
		}
	}
	// Consume the file-dependent action refresh now; its bindings are unchanged.
	revision := m.actions.revision
	m.syncActions()
	if revision != m.actions.revision {
		markPencodeRootDirtyByModel(m.fontResources, m)
		return
	}
	if m.refresh&pencodeRefreshSelection == 0 {
		m.selectionPrevious = before.path
	}
	m.refreshRegion(m.fontResources, pencodeRefreshEditor|pencodeRefreshSelection)
}
func (m *workspaceModel) finishSelectionRefresh(world *module.Content) {
	if m.refresh&pencodeRefreshSelection != 0 {
		markPencodeComponentDirty(world, m)
	} else {
		markPencodeRootDirtyByModel(world, m)
	}
}
