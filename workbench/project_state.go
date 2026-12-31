package workbench

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/onix-engine/onix/scene"
	"github.com/pencode-labs/pencode/internal/localstate"
)

// Session metadata contains no document contents or running process state.
// It is read on project open and checkpointed for window recovery.
type pencodeProjectState struct {
	EditorMain                  *editorPaneID     `json:"editorMain,omitempty"`
	ExpandedDirs                map[string]bool   `json:"expandedDirs,omitempty"`
	ActivePath                  string            `json:"activePath,omitempty"`
	Repository                  string            `json:"repository,omitempty"`
	SidebarWidth                string            `json:"sidebarWidth,omitempty"`
	PanelHeight                 string            `json:"panelHeight,omitempty"`
	SourceChangesWidth          string            `json:"sourceChangesWidth,omitempty"`
	SourceRepositoriesWidth     string            `json:"sourceRepositoriesWidth,omitempty"`
	OutputSource                string            `json:"outputSource,omitempty"`
	OutputFilter                string            `json:"outputFilter,omitempty"`
	EditorPanes                 []editorPaneState `json:"editorPanes,omitempty"`
	Tabs                        []pencodeTabState `json:"tabs,omitempty"`
	TreePosition                float32           `json:"treePosition,omitempty"`
	Dock                        dockLayout        `json:"dock,omitzero"`
	Panel                       pencodePanel      `json:"panel"`
	SidebarHidden               bool              `json:"sidebarHidden,omitempty"`
	SourceRepositoriesCollapsed bool              `json:"sourceRepositoriesCollapsed,omitempty"`
	AllDirectoriesCollapsed     bool              `json:"allDirectoriesCollapsed,omitempty"`
}

type pencodeTabState struct {
	Path       string  `json:"path"`
	Editor     string  `json:"editor,omitempty"`
	Caret      int     `json:"caret,omitempty"`
	Anchor     int     `json:"anchor,omitempty"`
	ScrollX    float32 `json:"scrollX,omitempty"`
	ScrollY    float32 `json:"scrollY,omitempty"`
	ForcedText bool    `json:"forcedText,omitempty"`
	Split      bool    `json:"split,omitempty"`
	Preview    bool    `json:"preview,omitempty"`
}

func (s *Session) projectStateFile(key string) string {
	if s == nil || s.stateDirectory == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(key))
	return filepath.Join(s.stateDirectory, "projects", hex.EncodeToString(digest[:])+".json")
}

func (m *workspaceModel) saveProjectStates() {
	for _, project := range m.projects {
		m.saveProjectState(project)
	}
}

func (m *workspaceModel) saveProjectState(p *pencodeProject) {
	if p.Loose {
		return
	}
	file := m.session.projectStateFile(p.historyKey)
	if file == "" {
		return
	}
	state := m.captureProjectState(p)
	if err := writeProjectState(file, &state); err != nil {
		m.logOutput("pencode", "[ERROR] "+m.tr("保存项目状态失败：")+err.Error())
	}
}

func (m *workspaceModel) captureProjectState(p *pencodeProject) pencodeProjectState {
	maps.DeleteFunc(p.ExpandedDirs, func(_ string, expanded bool) bool { return !expanded })
	if m.fontResources != nil && p == m.activeProjectState() {
		m.editor.saveView(m.fontResources, m)
		if !p.tree.restore {
			if scroll := m.fontResources.Ref[scene.UIScroll](p.tree.area); scroll != nil {
				p.tree.position = scroll.Position.Y()
			}
		}
	}
	layout := p.view.layout
	if p == m.activeProjectState() {
		layout = m.currentLayout()
	}
	state := pencodeProjectState{
		ExpandedDirs: p.ExpandedDirs, ActivePath: p.ActivePath, Repository: p.sourceControl.Snapshot.Repository.Root,
		TreePosition: p.tree.position, AllDirectoriesCollapsed: p.AllDirectoriesCollapsed,
		Dock: layout.dock, SidebarHidden: p.sidebarCollapsed, SidebarWidth: layout.sidebarWidth, PanelHeight: layout.panelHeight,
		SourceChangesWidth: layout.changesWidth, Panel: layout.panel, OutputFilter: layout.filter,
		SourceRepositoriesWidth: p.sourceControl.RepositoriesWidthStyle, SourceRepositoriesCollapsed: p.sourceControl.RepositoriesCollapsed,
	}
	if g := p.view.editors; g != nil && len(g.panes) > 0 {
		main := g.main.editorPaneID
		state.EditorMain = &main
		state.EditorPanes = make([]editorPaneState, 0, len(g.panes))
		for _, pane := range g.panes {
			state.EditorPanes = append(state.EditorPanes, pane.editorPaneState)
		}
	}
	if layout.source != nil {
		state.OutputSource = layout.source.Name
	}
	if p.restoring != nil {
		state.Tabs = slices.Clone(p.restoring.Tabs)
		if state.ActivePath == "" {
			state.ActivePath = p.restoring.ActivePath
		}
	}
	for _, path := range p.Tabs {
		f := p.Files[path]
		if f == nil || f.untitled() {
			if state.ActivePath == path {
				state.ActivePath = ""
			}
			continue
		}
		tab := pencodeTabState{Path: path, Editor: f.editorID, ForcedText: f.forcedText, Split: f.editorSplit, Preview: f.Preview,
			Caret: f.editorView.caret, Anchor: f.editorView.anchor, ScrollX: f.editorView.scrollX, ScrollY: f.editorView.scrollY}
		if p.restoring != nil {
			if index := slices.IndexFunc(state.Tabs, func(saved pencodeTabState) bool { return saved.Path == path }); index >= 0 {
				state.Tabs[index] = tab
				continue
			}
		}
		state.Tabs = append(state.Tabs, tab)
	}
	return state
}

func writeProjectState(name string, state *pencodeProjectState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return localstate.Write(name, data)
}

func (m *workspaceModel) restoreProjectState(p *pencodeProject) {
	file := m.session.projectStateFile(p.historyKey)
	if file == "" {
		return
	}
	data, err := localstate.Read(file)
	if os.IsNotExist(err) {
		return
	}
	state := &pencodeProjectState{}
	if err == nil {
		err = json.Unmarshal(data, state)
	}
	if err != nil {
		m.logOutput("pencode", "[ERROR] "+m.tr("读取项目状态失败：")+err.Error())
		return
	}
	m.applyProjectState(p, state)
}

func (m *workspaceModel) applyProjectState(p *pencodeProject, state *pencodeProjectState) {
	maps.DeleteFunc(state.ExpandedDirs, func(_ string, expanded bool) bool { return !expanded })
	p.ExpandedDirs, p.AllDirectoriesCollapsed = state.ExpandedDirs, state.AllDirectoriesCollapsed
	p.tree.position, p.tree.restore = min(0, state.TreePosition), true
	p.tree.revision++
	p.sourceControl.Snapshot.Repository = sourceRepository{Root: state.Repository, Backend: m.backend}
	p.sourceControl.FollowPath = state.ActivePath
	p.sourceControl.RepositoriesWidthStyle = state.SourceRepositoriesWidth
	p.sourceControl.RepositoriesCollapsed = state.SourceRepositoriesCollapsed
	p.sidebarCollapsed = !p.Loose && state.SidebarHidden
	p.view.editors = nil
	for _, pane := range state.EditorPanes {
		if pane.Target > dockEditor || pane.Edge < dockLeft || pane.Edge > dockBottom || pane.Share < 1200 || pane.Share > 8800 || pane.editorPaneID == (editorPaneID{}) {
			continue
		}
		if p.view.editors == nil {
			p.view.editors = &editorGroups{}
			if state.EditorMain != nil {
				p.view.editors.main.editorPaneID = *state.EditorMain
			}
		}
		if g := p.view.editors; g.byID[pane.editorPaneID] == nil {
			g.add(pane)
		}
	}
	m.dock = workbenchDock{}
	if state.Dock.valid() {
		m.dock.layout = state.Dock
	}
	m.sidebarWidthStyle = ""
	if width := paneWidth(state.SidebarWidth); width > 0 {
		m.sidebarWidthStyle = paneSizeStyle(state.SidebarWidth, "width:", int(width), "px;")
	}
	m.bottom.heightStyle, m.sourceChangesWidthStyle = state.PanelHeight, state.SourceChangesWidth
	m.bottom.active, m.bottom.source = pencodePanelClosed, nil
	if state.Panel <= pencodePanelDebug && state.Panel != pencodePanelExtension {
		m.bottom.active = state.Panel
	}
	m.bottom.filter = state.OutputFilter
	if state.OutputSource != "" {
		m.syncOutputChannels()
		for _, channel := range m.bottom.channels {
			if channel.Name == state.OutputSource {
				m.bottom.source = channel
				break
			}
		}
		if m.bottom.source == nil {
			m.bottom.source = m.outputStore().Channel(state.OutputSource)
		}
		m.bottom.options = m.bottom.options[:0]
	}
	m.syncActiveProjectFields()
	if m.bottom.active == pencodePanelTerminal && (m.terminals == nil || m.terminals.active == nil) {
		m.newTerminal()
	}
	if len(state.Tabs) == 0 {
		return
	}
	p.restoring = state
	if err := m.submitFileIO(&fileIOJob{kind: fileRestore, project: p, workspace: p.workspace.ID, restore: state}); err != nil {
		p.restoring = nil
		m.setProjectStatus(p, m.tr("恢复标签失败：")+err.Error())
	}
}

func (m *workspaceModel) acceptProjectRestore(r *fileIOResult) {
	p, state := r.job.project, r.job.restore
	if p.restoring != state {
		return
	}
	p.restoring = nil
	active := p.ActivePath
	sourceActive, selection := p.sourceControl.Active, p.sourceControl.Selection
	for i := range r.reload {
		item, saved := &r.reload[i], state.Tabs[i]
		if item.err != nil || p.Files[item.relative] != nil {
			continue // Deleted files do not prevent the other tabs from reopening.
		}
		acceptProjectFile(p, item.relative, saved.Preview, item.document, item.content)
		item.document = nil
		f := p.Files[item.relative]
		f.editorID, f.editorSplit = saved.Editor, saved.Split
		f.forcedText = saved.ForcedText || saved.Editor == pencodeTextEditor
		f.editorView = pencodeEditorView{caret: max(0, saved.Caret), anchor: max(0, saved.Anchor), scrollX: max(0, saved.ScrollX), scrollY: max(0, saved.ScrollY)}
	}
	if active != "" {
		p.ActivePath = active
	} else if p.Files[state.ActivePath] != nil {
		p.ActivePath = state.ActivePath
	}
	p.sourceControl.Active, p.sourceControl.Selection = sourceActive, selection
	if active == "" {
		p.sourceControl.FollowPath = p.ActivePath
		if p == m.activeProjectState() {
			// Restoring selection must not expand or recenter the saved tree.
			m.activePath = p.ActivePath
		}
	}
	m.syncActiveProjectFields()
}
