package workbench

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/protocol"
)

type sourceJobKind uint8

const (
	sourceQuery sourceJobKind = iota
	sourceWrite
	sourceRefresh
	sourcePush
)

func (kind sourceJobKind) writesRepository() bool {
	return kind == sourceWrite || kind == sourcePush
}

type sourceResult struct {
	Err               error
	TreeFiles         map[string]sourceRepositoryFiles
	Compare           *sourceBranchComparison
	BranchPicker      *sourceBranchPicker
	Snapshot          *sourceSnapshot
	Tab               *sourceTab
	Page              *sourceHistoryPage
	SavedKey, Message string
	PageRefs          string
	Hash              string
	RepositoryError   string
	DiffPath          string
	ResolvedFolder    string
	Files             []sourceFile
	Repositories      []string
	RepositoryRefs    []string
	RepositorySync    []sourceSyncStatus
	PageOffset        int
	Selection         uint64
	StatusOnly        bool
	Staged            bool
	Reload            bool
}

type sourceClickBinding struct {
	Handler  htmlui.ClickHandler
	Node     htmlui.Node
	Revision uint64
}

type sourcePanelKey struct {
	Icons                                   *pencodeFileIcons
	Files, CommitFiles                      *sourceFile
	Commits                                 *sourceCommit
	RepositoryError                         string
	ChangesWidthStyle                       string
	Message, Selected, MergeMessage         string
	Tools                                   sourceToolsKey
	Repositories                            sourceRepositoryListKey
	Changes                                 [3]sourceRowRange
	Sync                                    sourceSyncStatus
	First, Visible                          int
	TreeRevision, HistoryRevision           uint64
	ChangeRevision                          uint64
	FileCount, CommitCount, CommitFileCount int
	Modal, HasMore, Multiline, Syncing      bool
	Resizing                                pencodeResizeTarget
	ChangesOnly                             bool
}

type sourceToolsKey struct {
	Theme       *pencodeTheme
	Locale      string
	Busy        bool
	Unavailable bool
	Rebasing    bool
	Refreshing  bool
	Open        bool
}

func sourceFirst[T any](values []T) *T {
	if len(values) != 0 {
		return &values[0]
	}
	return nil
}

// UI state belongs to one project. A job only receives captured immutable values;
// its bounded result is applied by the foreground, including for inactive projects.
type pencodeSourceControl struct {
	history                                 localHistory
	lastClickAt                             time.Time
	Context                                 context.Context
	Collapsed                               map[string]bool
	gutterTab                               *sourceTab
	diffPaneTab                             *sourceTab
	Owner                                   *workspaceModel
	RepositoryViews                         map[string]sourceRepositoryView
	selectedRepositories                    map[string]*sourceChangeSection
	changeSections                          []*sourceChangeSection
	lineTotals                              sourceLineCounts
	statsDone                               chan sourceLineResult
	statsCancel                             context.CancelFunc
	repositoryAnchor                        string
	repositoryJobs                          map[string]sourceRepositoryJob
	Handlers                                map[string]sourceClickBinding
	Cancel                                  context.CancelFunc
	RefreshCancel                           context.CancelFunc
	Done                                    chan sourceResult
	branchPicker, promptPicker              *sourceBranchPicker
	mergeBranch                             sourceBranch
	BranchTrigger                           string
	jobRoot                                 string
	noticeRoot                              string
	noticeFiles                             sourceUnresolvedFiles
	refreshButton                           string
	RepositoryError                         string
	RepositoriesWidthStyle                  string
	lastClick                               string
	OpenID, OpenKey                         string
	menuCompare                             string
	toolsMenuStyle                          string
	MenuHash                                string
	MenuPath, menuGroup                     string
	FollowPath                              string
	Prompt, PromptHash, PromptValue, Notice string
	changeCountText                         string
	PendingOpen                             string
	Active                                  string
	CommitMessage, SelectedHash             string
	FocusedModal, FocusedTab                string
	TabClose                                []pencodeEditorTab
	Tabs                                    []*sourceTab
	CommitFiles                             []sourceFile
	RepositoryRefs                          []string
	RepositorySync                          []sourceSyncStatus
	Repositories                            []string
	view, overlayView                       sourceVNodeView
	branchView                              sourceVNodeView
	panelView, toolsView                    sourceVNodeView
	repositoryView                          sourceVNodeView
	toolsKey                                sourceToolsKey
	overview                                sourceOverview
	changeTrees                             [3]sourceTreeCache
	commitTree                              sourceTreeCache
	repositoryKey                           sourceRepositoryListKey
	Snapshot                                sourceSnapshot
	inlinePaint                             [2]sourceInlinePaint
	branchKey                               sourceBranchMenuKey
	panelKey                                sourcePanelKey
	diffEditors                             [2]pencodeEditor
	mergeEditor                             pencodeEditor
	syncRevision, changeRevision            uint64
	TreeRevision                            uint64
	RenderRevision, BoundRevision           uint64
	GraphFirst, GraphVisible                int
	BranchIndex                             int
	changeCount                             int
	BranchSubIndex                          int
	PendingSelection                        uint64
	Selection                               uint64
	languageSide                            int
	gutterRevision                          uint64
	MessageAnchor, MessageCaret             int
	ExpandedCommit                          int
	GraphScrollY                            float32
	BranchHeight, BranchWidth               float32
	MenuX, MenuY                            float32
	BranchSubX, BranchSubY, BranchSubWidth  float32
	gutterY                                 float32
	changesPosition, changesHeight          float32
	OpenPinned                              bool
	JobKind                                 sourceJobKind
	RestoreGraph                            bool
	restoreChanges                          bool
	RefreshPending, RefreshStarted          bool
	MessageMultiline, MessageFocus          bool
	RestoreMessage                          bool
	RestoreScroll                           bool
	MenuOpen                                bool
	BranchSubmenu                           bool
	RepositoriesLoaded                      bool
	repositoriesChangedDuringJob            bool
	RepositoriesCollapsed                   bool
	BranchFocus                             bool
	BranchMenuOpen                          bool
	PendingPinned                           bool
	statsDirty, changesOnly                 bool
}

func (s *pencodeSourceControl) activeTab() *sourceTab {
	for _, t := range s.Tabs {
		if t.Key == s.Active {
			return t
		}
	}
	return nil
}
func (s *pencodeSourceControl) unsaved() bool {
	return sourceTabsUnsaved(s.Tabs)
}
func sourceTabsUnsaved(tabs []*sourceTab) bool {
	for _, tab := range tabs {
		if tab.Result != tab.Saved {
			return true
		}
	}
	return false
}
func (s *pencodeSourceControl) unsavedRepositories() bool {
	if s.unsaved() {
		return true
	}
	for _, view := range s.RepositoryViews {
		if sourceTabsUnsaved(view.Tabs) {
			return true
		}
	}
	return false
}
func (s *pencodeSourceControl) busy() bool {
	root := s.Snapshot.Repository.Root
	return s.repositoryJobs[root].Done != nil || s.Done != nil && (s.JobKind != sourceRefresh || root == "")
}

func (s *pencodeSourceControl) tabCloseBlocked() bool {
	// Repository jobs update snapshots independently of open comparisons.
	return s.Done != nil && s.JobKind != sourceRefresh && s.JobKind != sourcePush
}

func (s *pencodeSourceControl) cancelRefresh() {
	if s.RefreshCancel != nil {
		s.RefreshCancel()
		s.RefreshCancel = nil
		s.Done = nil
		s.refreshButton = ""
	}
}

func (s *pencodeSourceControl) modal() bool {
	return s.Prompt != "" || s.Notice != "" || s.graphDialog() != nil
}
func (s *pencodeSourceControl) visible() bool { return s.Active != "" }
func (s *pencodeSourceControl) stop() {
	closeComparisons := func(tabs []*sourceTab) {
		for _, tab := range tabs {
			if tab.graph != nil {
				tab.graph.stop()
			}
			if tab.comparison != nil {
				tab.comparison.close()
			}
		}
	}
	closeComparisons(s.Tabs)
	for _, view := range s.RepositoryViews {
		closeComparisons(view.Tabs)
	}
	s.cancelRefresh()
	s.cancelLineStats()
	if s.Cancel != nil {
		s.Cancel()
		s.Cancel = nil
	}
	s.Context = nil
	s.Done = nil
	clear(s.repositoryJobs)
	s.syncRevision++
	s.PendingOpen, s.PendingPinned = "", false
	s.RepositoriesLoaded = false
	s.RefreshPending, s.RefreshStarted = false, false
	s.BranchMenuOpen, s.BranchSubmenu, s.BranchFocus = false, false, false
	s.BranchTrigger, s.branchPicker = "", nil
}
func (m *workspaceModel) sourceState() *pencodeSourceControl {
	if p := m.activeProjectState(); p != nil {
		return &p.sourceControl
	}
	return &m.sourceControl
}
func (m *workspaceModel) sourceChanged() {
	if m.fontResources != nil {
		markPencodeRootDirtyByModel(m.fontResources, m)
	}
}
func (m *workspaceModel) sourceHasDrafts() bool {
	return m.sourceHasDraftsIn(m.sourceState().Snapshot.Repository.Root)
}

func (m *workspaceModel) sourceHasDraftsIn(root string) bool {
	// Repository roots can enclose more than one open project.
	for _, p := range m.projects {
		for _, f := range p.Files {
			if f.Dirty && !f.untitled() && sourceRepositoryForPath([]string{root}, editorFilePath(p.Path, f.Path)) != "" {
				return true
			}
		}
		if p.sourceControl.unsavedIn(root) {
			return true
		}
	}
	return m.sourceControl.unsavedIn(root)
}

func (s *pencodeSourceControl) unsavedIn(root string) bool {
	if sourceRepositoryForPath([]string{root}, s.Snapshot.Repository.Root) != "" && s.unsaved() {
		return true
	}
	for repository, view := range s.RepositoryViews {
		if sourceRepositoryForPath([]string{root}, repository) != "" && sourceTabsUnsaved(view.Tabs) {
			return true
		}
	}
	return false
}
func (m *workspaceModel) sourceJob(kind sourceJobKind, job func() sourceResult) {
	s := m.sourceState()
	m.projectSourceJob(s, s.Snapshot.Repository.Root, kind, job)
}

func (m *workspaceModel) projectSourceJob(s *pencodeSourceControl, root string, kind sourceJobKind, job func() sourceResult) {
	if s.Done != nil {
		return
	}
	if s.Context == nil {
		s.Context, s.Cancel = context.WithCancel(context.Background())
	}
	ctx, done, wake := s.Context, make(chan sourceResult, 1), m.backgroundWake()
	selection := s.Selection
	s.Done, s.JobKind, s.jobRoot = done, kind, root
	s.repositoriesChangedDuringJob = false
	m.sourceChanged()
	go func() {
		result := job()
		result.Selection = selection
		done <- result
		if ctx.Err() == nil && wake != nil {
			wake()
		}
	}()
}
func (m *workspaceModel) refreshSourceControl() {
	m.refreshProjectSourceControl(m.activeProjectState(), false)
}

func (m *workspaceModel) refreshProjectSourceControl(owner *pencodeProject, background bool) {
	s, project, backend, activePath := &m.sourceControl, m.projectPath, m.backend, m.activePath
	if owner != nil {
		s, project, backend, activePath = &owner.sourceControl, owner.Path, owner.backend, owner.ActivePath
	}
	if s.Done != nil || s.repositoryJobs[s.Snapshot.Repository.Root].Done != nil || project == "" {
		return
	}
	discover := !s.RepositoriesLoaded || s.Snapshot.Repository.Root == ""
	var index uint64
	if discover && background && owner != nil && owner.watch != nil && !owner.watch.failed.Load() && !owner.treePending {
		// The first indexed batch arrives after Git marker discovery. Let that
		// worker wake us instead of starting a second walk during startup.
		if owner.loadingTree() {
			if owner.index == 0 {
				return
			}
			index = owner.index
		} else if owner.scan == nil && owner.treeRepositories != nil {
			index = owner.index
		}
	}
	s.RefreshPending, s.RefreshStarted = false, true
	if s.Context == nil {
		s.Context, s.Cancel = context.WithCancel(context.Background())
	}
	directory := s.Snapshot.Repository.Root
	if directory == "" {
		directory = project
	}
	if s.FollowPath == activePath && s.Snapshot.Repository.Root != "" {
		activePath = ""
	}
	roots := s.Repositories
	statusOnly := s != m.sourceState() || !s.visible() && m.bottom.active != pencodePanelSourceControl && !s.modal()
	ctx, cancel := context.WithCancel(s.Context)
	s.RefreshCancel = cancel
	m.projectSourceJob(s, directory, sourceRefresh, func() sourceResult {
		r := sourceRepository{Root: directory, Context: ctx, Backend: backend}
		var repositories []string
		if discover {
			var err error
			repositories, err = backend.IndexRepositories(ctx, project, index)
			if remote, ok := errors.AsType[*protocol.Error](err); index != 0 && ok && remote.Code == protocol.NotFound {
				// A newer explorer snapshot can retire this one during the request.
				repositories, err = backend.GitRepositories(ctx, project)
			}
			if err != nil {
				return sourceResult{RepositoryError: err.Error()}
			}
			if len(repositories) == 0 {
				return sourceResult{Repositories: repositories, RepositoryError: "No Git repositories found"}
			}
			if !slices.Contains(repositories, directory) {
				directory = repositories[0]
			}
			if activePath != "" {
				if root := sourceRepositoryForPath(repositories, editorFilePath(project, activePath)); root != "" {
					directory = root
				}
			}
			r.Root = directory
		}
		if repositories != nil {
			roots = repositories
		}
		snapshot, err := r.refreshSnapshot(statusOnly)
		result := sourceResult{Repositories: repositories, Snapshot: &snapshot, Err: err, StatusOnly: statusOnly}
		r.readRepositories(roots, &result, true)
		return result
	})
}

func (m *workspaceModel) sourceErrorMessage(result sourceResult) (string, bool) {
	if missingSourceSubmodule(result.Err) != "" {
		return result.Err.Error(), true
	}
	if !result.expectedGitError() {
		return result.Err.Error(), false
	}
	if sourcePushRejected(result.Err) {
		return m.tr("远程有新的提交，请先同步远程再推送。"), true
	}
	if result.Snapshot.Rebasing {
		return "Rebase has conflicts. Resolve and stage them in Merge Changes, then choose Continue Rebase.", true
	}
	return m.tr("合并存在冲突，请在 Merge Changes 中解决后提交。"), true
}

func (m *workspaceModel) pollSourceResult(s *pencodeSourceControl, project *pencodeProject) bool {
	changed := m.pollSourceRepositoryJobs(s, project)
	if s.Done == nil {
		if s.PendingOpen != "" && !s.busy() {
			pending, pinned := s.PendingOpen, s.PendingPinned
			s.PendingOpen, s.PendingPinned = "", false
			if s.PendingSelection == s.Selection && s == m.sourceState() && !s.modal() {
				m.sourceAction(pending)
				if pinned && s.OpenID == pending {
					s.OpenPinned = true
				}
			}
		}
		return changed
	}
	select {
	case result := <-s.Done:
		openDiff := result.DiffPath != "" && result.Selection == s.Selection && s == m.sourceState()
		pending, pinned, pendingSelection := s.PendingOpen, s.PendingPinned, s.PendingSelection
		s.PendingOpen, s.PendingPinned = "", false
		s.Done = nil
		s.cancelRefresh()
		if c := result.Compare; c != nil {
			for _, tab := range s.Tabs {
				if tab.Key == c.key {
					tab.branches = c
					break
				}
			}
		}
		if result.BranchPicker != nil {
			if s.BranchMenuOpen {
				s.BranchMenuOpen = result.Err == nil
				s.branchPicker = result.BranchPicker
				s.selectCurrentBranch()
				s.BranchFocus = true
			} else {
				result.Err = nil
			}
		}
		if result.Repositories != nil {
			if !slices.Equal(result.Repositories, s.Repositories) {
				s.Repositories = result.Repositories
				if s.selectedRepositories != nil {
					s.rebuildSourceSections(project, sourceRowRange{}, true)
					if len(s.changeSections) < 2 {
						s.clearSourceSections()
					}
				}
				if s.RepositoriesLoaded {
					// Initial discovery must retain an explicitly restored repository.
					s.FollowPath = ""
				}
			}
			// A native repository change can arrive after the worker reads its snapshot.
			s.RepositoriesLoaded = !s.repositoriesChangedDuringJob
		}
		if result.RepositoryRefs != nil && !slices.Equal(result.RepositoryRefs, s.RepositoryRefs) {
			s.RepositoryRefs = result.RepositoryRefs
		}
		if result.RepositorySync != nil && !slices.Equal(result.RepositorySync, s.RepositorySync) {
			s.RepositorySync = result.RepositorySync
		}
		if result.RepositoryError != "" {
			if s.Snapshot.Repository.Root != "" {
				s.selectRepository(sourceRepository{})
			}
			s.RepositoryError = result.RepositoryError
			s.Snapshot = sourceSnapshot{}
			s.SelectedHash, s.CommitFiles = "", nil
			s.GraphFirst, s.GraphScrollY, s.RestoreGraph = 0, 0, true
			s.MenuOpen, s.BranchMenuOpen = false, false
		}
		if snapshot := result.Snapshot; snapshot != nil && snapshot.Repository.Root != "" {
			if s.JobKind.writesRepository() && snapshot.Repository.Root == s.jobRoot && s.jobRoot != s.Snapshot.Repository.Root {
				s.cacheRepositorySnapshot(s.jobRoot, snapshot)
			} else {
				if snapshot.Repository.Root != s.Snapshot.Repository.Root {
					visible := s.visible()
					s.selectRepository(snapshot.Repository)
					if !visible {
						s.Active, s.RestoreScroll = "", false
					}
				}
				s.applySourceSnapshot(snapshot, result.StatusOnly)
				if result.Staged && result.Err == nil && s == m.sourceState() && m.bottom.active == pencodePanelSourceControl {
					s.restoreChanges = true
				}
			}
		}
		s.updateSourceSections(result.TreeFiles, result.Snapshot)
		if project != nil && (result.Repositories != nil || result.TreeFiles != nil || result.Snapshot != nil) {
			if project.treeGit.update(project.Path, s.Repositories, result.TreeFiles, result.Snapshot) {
				s.syncRevision++
			}
		}
		if result.Page != nil && result.Err == nil && result.PageRefs == s.Snapshot.HistoryRefs && result.PageOffset == len(s.Snapshot.Commits) {
			s.Snapshot.Commits = append(s.Snapshot.Commits, result.Page.Commits...)
			s.Snapshot.Graph, s.Snapshot.HasMore = result.Page.Graph, result.Page.HasMore
		}
		if branch, ok := result.Err.(sourceUnmergedBranch); ok {
			s.Prompt, s.PromptHash = "force-delete-branch", branch.Ref
			s.promptPicker = &sourceBranchPicker{Root: s.jobRoot, Branches: []sourceBranch{sourceBranch(branch)}}
		} else if files, ok := result.Err.(sourceUnresolvedFiles); ok {
			s.Notice, s.noticeFiles, s.noticeRoot = m.tr(sourceUnresolvedMessage), files, s.jobRoot
		} else if result.Err != nil && !result.StatusOnly {
			if s.JobKind != sourceRefresh && missingSourceSubmodule(result.Err) != "" {
				s.RefreshPending = true
			}
			message, expected := m.sourceErrorMessage(result)
			if expected {
				m.setProjectStatus(project, message)
			} else {
				s.Notice = message
			}
		}
		if result.Hash != "" && result.Hash == s.SelectedHash && result.Err == nil {
			height := s.graphDetailsHeight()
			s.CommitFiles = result.Files
			s.resizeGraphDetails(height)
		}
		if tab := result.Tab; tab != nil && tab.Preview && result.Selection != s.Selection && !(s.OpenKey == tab.Key && s.OpenPinned) {
			result.Tab = nil
		}
		if tab := result.Tab; tab != nil && result.Err == nil {
			if s.OpenKey == tab.Key && s.OpenPinned {
				tab.Preview = false
			}
			found := false
			for i, old := range s.Tabs {
				if old.Key == tab.Key {
					tab.Preview = tab.Preview && old.Preview && old.Result == old.Saved
					// Revalidate both sides on every list click, but keep paint and
					// native editor state when the comparison has not changed.
					if old.Result != old.Saved || !old.Binary && !tab.Binary &&
						old.SubmoduleSummary == tab.SubmoduleSummary &&
						old.Local == tab.Local && old.Incoming == tab.Incoming &&
						old.Saved == tab.Saved && old.Disk == tab.Disk {
						old.Preview = tab.Preview
						tab = old
					} else {
						tab.ScrollX, tab.ScrollY, tab.FirstRow = old.ScrollX, old.ScrollY, old.FirstRow
						s.releaseTab(old)
						tab.tabOrder = old.tabOrder
						s.Tabs[i] = tab
					}
					found = true
					break
				}
			}
			if !found && result.Selection == s.Selection {
				for i, old := range s.Tabs {
					if !old.Preview {
						continue
					}
					if old.Result != old.Saved {
						old.Preview = false
						continue
					}
					// A double click also consumes the preview slot, even if its
					// first click's job has not completed yet.
					s.releaseTab(old)
					tab.tabOrder = old.tabOrder
					s.Tabs[i], found = tab, true
					break
				}
			}
			if !found {
				s.Tabs = append(s.Tabs, tab)
			}
			if result.Selection == s.Selection {
				m.projectActions(project).ui.setEditor(nil)
				s.Active, s.RestoreScroll = tab.Key, true
				if s == m.sourceState() && m.bottom.active == pencodePanelSourceControl {
					m.showEditor()
				}
			}
		}
		if result.SavedKey != "" {
			for _, tab := range s.Tabs {
				if tab.Key == result.SavedKey {
					tab.Saved, tab.Disk = tab.Result, tab.Result
				}
			}
		}
		if result.ResolvedFolder != "" && s.Snapshot.Repository.Root == s.jobRoot {
			m.closeResolvedSourceTabs(s, result.ResolvedFolder)
		}
		if result.Message != "" && result.Err == nil {
			if project != nil {
				m.setProjectStatus(project, result.Message)
			} else {
				m.status = result.Message
			}
		}
		if result.Reload && project != nil {
			m.reloadSourceFiles(project)
		}
		if pending != "" && (pendingSelection == s.Selection || openDiff && pendingSelection == result.Selection) && s == m.sourceState() && !s.modal() {
			m.sourceAction(pending)
			if pinned && s.OpenID == pending {
				s.OpenPinned = true
			}
		}
		if openDiff && pending == "" && result.Err == nil && !s.modal() {
			m.openSourceDiffPath(result.DiffPath)
		}
		return true
	default:
		return changed
	}
}

func (s *pencodeSourceControl) applySourceSnapshot(snapshot *sourceSnapshot, statusOnly bool) {
	s.RepositoryError = ""
	next := *snapshot
	if statusOnly {
		next = s.Snapshot
		next.Repository, next.Files, next.Groups = snapshot.Repository, snapshot.Files, snapshot.Groups
		next.Branch, next.MergeMessage = snapshot.Branch, snapshot.MergeMessage
		next.Rebasing, next.Sync, next.HasHead = snapshot.Rebasing, snapshot.Sync, snapshot.HasHead
	}
	next.Repository.Context = s.Context
	if slices.Equal(next.Branches, s.Snapshot.Branches) {
		next.Branches = s.Snapshot.Branches
	}
	if slices.Equal(next.Files, s.Snapshot.Files) {
		next.Files, next.Groups = s.Snapshot.Files, s.Snapshot.Groups
	}
	if next.HistoryRefs == s.Snapshot.HistoryRefs && len(s.Snapshot.Commits) >= len(next.Commits) {
		next.HistoryRefs = s.Snapshot.HistoryRefs
		next.sourceHistoryPage = s.Snapshot.sourceHistoryPage
	} else if next.HistoryRefs != s.Snapshot.HistoryRefs {
		s.GraphFirst, s.GraphScrollY, s.RestoreGraph = 0, 0, true
		s.SelectedHash, s.CommitFiles = "", nil
	}
	if next.MergeMessage != "" && s.CommitMessage == "" {
		s.CommitMessage = next.MergeMessage
		s.RestoreMessage = true
	}
	s.Snapshot = next
	s.statsDirty = true
	s.updateRepositoryHead(snapshot)
}

// Refresh only clean buffers after a workspace mutation. An edit made while Git
// was running must never be overwritten by the completion callback.
func (m *workspaceModel) reloadSourceFiles(project *pencodeProject) {
	m.startProjectScan(project, treeScanChanges)
	if err := m.requestFileReload(project, true); err != nil {
		m.setProjectStatus(project, err.Error())
	}
}

// The toolbar is the only Git context menu without a commit or file target.
func (s *pencodeSourceControl) toolsMenuOpen() bool {
	return s.MenuOpen && s.MenuHash == "" && s.MenuPath == ""
}

func (m *workspaceModel) positionSourceToolsMenu(world *module.Content) bool {
	s := m.sourceState()
	trigger, _ := world.HTMLNode(m.surface, "sc-tools-more")
	root, _ := world.HTMLNode(m.surface, "pencode-root")
	button, visible := trigger.Bounds()
	area, ok := root.Bounds()
	if !visible || !ok || s.busy() || s.modal() {
		s.MenuOpen = false
		return true
	}
	const gap = 4
	width := min(float32(160), area.Width-2*gap)
	height := float32(len(s.toolsKey.actions())*27 + 12)
	x := max(gap, min(button.X+button.Width-area.X, area.Width-gap)-width)
	y := button.Y + button.Height - area.Y + gap
	if y+height > area.Height-gap {
		y = max(gap, button.Y-area.Y-height-gap)
	}
	previous := s.toolsMenuStyle
	s.toolsMenuStyle = languageUnderlineStyle(previous, x, y, width, height)
	return previous != s.toolsMenuStyle
}

func (m *workspaceModel) updateSourceControl(world *module.Content, state *input.State) bool {
	changed := false
	for _, p := range m.projects {
		if m.pollSourceResult(&p.sourceControl, p) {
			changed = true
		}
	}
	if len(m.projects) == 0 && m.pollSourceResult(&m.sourceControl, nil) {
		changed = true
	}
	s := m.sourceState()
	if h := &s.history; h.menu && (m.bottom.active != pencodePanelSourceControl || s.modal()) {
		h.menu = false
		changed = true
	}
	if m.bottom.active == pencodePanelSourceControl && (s.statsDirty || s.statsDone != nil) && m.updateSourceLineStats(s) {
		changed = true
	}
	if m.bottom.active == pencodePanelSourceControl && s.history.expanded && s.history.refresh && s.history.loading == nil && !s.history.menu {
		m.refreshFileHistory()
		changed = true
	}
	if m.followSourceRepository() {
		changed = true
	}
	if s.MenuOpen && s.menuCompare != "" && s.menuCompare != s.Active {
		s.MenuOpen = false
		changed = true
	}
	if (s.MenuOpen && s.menuCompare == "" || s.BranchMenuOpen) && m.bottom.active != pencodePanelSourceControl {
		s.MenuOpen, s.BranchMenuOpen = false, false
		changed = true
	}
	if m.projectPath != "" && (s.RefreshPending || !s.RefreshStarted) && !s.busy() && s.Done == nil && !s.modal() && !s.BranchMenuOpen && !s.MenuOpen {
		m.refreshProjectSourceControl(m.activeProjectState(), true)
		changed = true
	}
	for _, project := range m.projects {
		other := &project.sourceControl
		if other != s && (other.RefreshPending || !other.RefreshStarted) && !other.busy() && other.Done == nil && !other.modal() {
			m.refreshProjectSourceControl(project, true)
			changed = true
		}
	}
	if !s.visible() && m.bottom.active != pencodePanelSourceControl && !s.modal() {
		return changed
	}
	if s.toolsMenuOpen() {
		changed = m.positionSourceToolsMenu(world) || changed
	}
	if s.BranchMenuOpen {
		x, y, width, height := s.MenuX, s.MenuY, s.BranchWidth, s.BranchHeight
		m.positionSourceBranches(world)
		changed = changed || !s.BranchMenuOpen || x != s.MenuX || y != s.MenuY || width != s.BranchWidth || height != s.BranchHeight
	}
	tab := s.activeTab()
	if tab != nil && tab.graph != nil {
		m.updateCodeGraph(world, state, tab)
	}
	if tab != nil && tab.branches != nil {
		changed = m.updateBranchComparison(s, tab.branches) || changed
	}
	if state == nil {
		return changed
	}
	changed = m.updateSourceOverview(world, state) || changed
	pointer := state.Pointer()
	zoom := max(float32(m.settings.Zoom)/100, .01)
	x, y := pointer.X/zoom, pointer.Y/zoom
	if m.updateLocalHistoryMenu(world, state, x, y) {
		return true
	}
	if s.BranchMenuOpen && (state.MousePressed(input.MouseLeft) || state.MousePressed(input.MouseRight)) {
		anchor, ok := m.sourceBranchAnchor(world)
		if !(ok && languageRectContains(anchor, x, y)) && !m.pointerInsideRefs(world, x, y, []string{"sc-branch-menu", "sc-branch-submenu"}) {
			s.BranchMenuOpen = false
			changed = true
		}
	}
	if s.MenuOpen && (state.MousePressed(input.MouseLeft) || state.MousePressed(input.MouseRight)) &&
		!m.pointerInsideRefs(world, x, y, []string{"sc-context-menu"}) &&
		!(s.toolsMenuOpen() && m.pointerInsideRefs(world, x, y, []string{"sc-tools-more"})) {
		s.MenuOpen = false
		changed = true
	}
	if !s.modal() && s.BranchMenuOpen && !s.repositoryBusy(s.branchMenu().Root) {
		if pointer.DeltaX != 0 || pointer.DeltaY != 0 || pointer.WheelY != 0 || state.MousePressed(input.MouseLeft) || state.MousePressed(input.MouseRight) {
			changed = m.hoverSourceBranches(world, x, y) || changed
		}
		changed = m.positionSourceBranchSubmenu(world) || changed
	}
	if tab != nil && tab.branches != nil && !s.modal() && !s.busy() && !s.BranchMenuOpen && state.MousePressed(input.MouseRight) && m.compareContextMenu(world, tab.branches, x, y) {
		return true
	}
	if s.modal() || m.bottom.active != pencodePanelSourceControl || !state.MousePressed(input.MouseRight) {
		return changed
	}
	// Tree rows have a fixed height, including virtual spacers. Resolve the
	// clicked path directly without building an escaped ID for every file.
	openTree := func(section *sourceChangeSection, kind, prefix string, rows []sourceTreeRow, offset float32) bool {
		if len(rows) == 0 {
			return false
		}
		tree, ok := world.HTMLNode(m.surface, prefix+"sc-tree:"+kind)
		if !ok {
			return false
		}
		rect, ok := tree.Bounds()
		rect.Y += offset
		if !ok || !languageRectContains(rect, x, y) {
			return false
		}
		i := int(y-rect.Y) / sourceChangeRowHeight
		if i < 0 || i >= len(rows) {
			return false
		}
		row := rows[i]
		target, hash, height := row.Path, "", float32(45)
		if row.File == nil {
			if kind != "merge" {
				return false
			}
			target += "/"
			height = 75
		} else if kind == "merge" {
			height = 105
		} else if kind == "history" {
			hash = s.SelectedHash
		}
		if section != nil && !m.activateSourceSection(section) {
			return false
		}
		root, _ := world.HTMLNode(m.surface, "pencode-root")
		area, _ := root.Bounds()
		s.MenuPath, s.MenuHash, s.menuGroup, s.menuCompare = target, hash, kind, ""
		s.MenuOpen, s.BranchMenuOpen = true, false
		s.MenuX, s.MenuY = clampLanguagePopup(x-area.X, y-area.Y, area, 270, height)
		return true
	}
	if !s.busy() && m.pointerInsideRefs(world, x, y, []string{"sc-changes-list"}) {
		openMenu := func(section *sourceChangeSection) bool {
			trees, prefix := &s.changeTrees, ""
			if section != nil {
				trees, prefix = &section.trees, section.prefix
			}
			for i, group := range sourceChangeGroups {
				if openTree(section, group.Kind, prefix, trees[i].rows, -s.changesPosition) {
					return true
				}
			}
			return false
		}
		if len(s.changeSections) == 0 {
			changed = openMenu(nil) || changed
		} else {
			for _, section := range s.changeSections {
				if !section.folded && openMenu(section) {
					changed = true
					break
				}
			}
		}
	}
	if m.pointerInsideRefs(world, x, y, []string{"sc-graph"}) {
		offset := s.GraphScrollY
		if s.SelectedHash != "" && openTree(nil, "history", "", s.historyTree(), offset) {
			return true
		}
		for _, c := range s.graphWindow() {
			if node, ok := world.HTMLNode(m.surface, "sc-commit:"+c.Hash); ok {
				bounds, ok := node.Bounds()
				bounds.Y += offset
				if ok && languageRectContains(bounds, x, y) {
					root, _ := world.HTMLNode(m.surface, "pencode-root")
					area, _ := root.Bounds()
					s.MenuPath, s.menuCompare = "", ""
					s.MenuHash, s.MenuOpen, s.BranchMenuOpen = c.Hash, true, false
					s.MenuX, s.MenuY = max(0, min(x-area.X, area.Width-270)), max(0, min(y-area.Y, area.Height-300))
					changed = true
					break
				}
			}
		}
	}
	return changed
}

func (m *workspaceModel) handleSourceEvent(event htmlui.Event) bool {
	id := event.ID
	if id == "status-source-control" {
		id = "sc-toggle"
	}
	if !strings.HasPrefix(id, "sc-") {
		return false
	}
	s := m.sourceState()
	switch event.Kind {
	case htmlui.EventInput:
		switch id {
		case "sc-message":
			// A replaced single-line input can still have a queued event.
			if s.MessageFocus {
				return true
			}
			if m.fontResources != nil && event.Target != 0 {
				if current, ok := m.fontResources.HTMLControl(m.surface, id); !ok || current != event.Target {
					return true
				}
			}
			s.CommitMessage = event.Value
			if s.MessageMultiline && !strings.ContainsRune(event.Value, '\n') {
				s.MessageMultiline = false
				if m.fontResources != nil {
					if field, ok := m.fontResources.Get[engineui.TextField](event.Target); ok && field.Focused {
						s.MessageFocus = true
						s.MessageAnchor, s.MessageCaret = field.Anchor, field.Caret
					}
				}
			}
		case "sc-prompt-value":
			s.PromptValue = event.Value
		case "sc-merge-result":
			if t := s.activeTab(); t != nil && !s.busy() {
				value := event.Value
				if event.Document {
					value = event.Snapshot.String()
				}
				t.editResult(value)
			}
		case "sc-code-right-input":
			if t := s.activeTab(); t != nil && t.editable() && !s.busy() {
				value := event.Value
				if event.Document {
					value = event.Snapshot.String()
				}
				if value != t.Result {
					old := snapshotText(t.Result)
					t.editResult(value)
					s.languageSide = 1
					event.Value, event.Document = value, false
					m.scheduleLanguageCompletion(m.fontResources, event, old)
				}
			}
		}
	case htmlui.EventClick:
		m.sourceAction(id)
	}
	return true
}

func (m *workspaceModel) renderSourceStatus(view *htmlui.View) {
	s := m.sourceState()
	if count := len(s.Snapshot.Files); s.changeCount != count || s.changeCountText == "" {
		s.changeCount, s.changeCountText = count, strconv.Itoa(count)
	}
	setPanelVisible(view, "status-source-count", s.changeCount != 0)
	view.Text("status-source-count", s.changeCountText)
}

func (m *workspaceModel) renderSourceWorkspace(view *htmlui.View) {
	s := m.sourceState()
	s.RenderRevision++
	m.renderSourceStatus(view)
	view.Event("status-source-control", htmlui.EventClick)
	view.Attr("status-source-control", "aria-expanded", strconv.FormatBool(m.bottom.active == pencodePanelSourceControl))
	// Input already carries each edit. A later change on blur can replay the
	// previous value after a merge resolution, undo or tab switch.
	for _, ref := range []string{"source-content", "source-overlay", "source-pane"} {
		view.Event(ref, htmlui.EventInput)
	}
	if m.projectPath == "" {
		view.Attr("status-source-control", "disabled", "")
	} else {
		view.RemoveAttr("status-source-control", "disabled")
	}
	tab := s.activeTab()
	custom := tab != nil && tab.comparison != nil && m.comparisonProvider(tab.Path) != nil && m.backendConnected()
	setPanelVisible(view, "source-content", s.visible() && !custom)
	if s.visible() {
		view.Attr("editor-body", "class", "pencode-editor-body source-active")
		if tab != nil && tab.overviewTab() {
			view.Attr("editor-header", "hidden", "")
		} else if tab != nil {
			full := m.editorTabPath(pencodeEditorTab{source: tab})
			path := tab.Path
			if relative, err := filepath.Rel(m.projectPath, full); err == nil {
				path = filepath.ToSlash(relative)
			}
			m.renderEditorPath(view, path)
		}
		view.Attr("editor-empty", "hidden", "")
		b := &s.view
		b.reset()
		if !custom {
			m.renderSourceTabs(b)
		}
		view.Keyed("source-content", b.nodes())
	} else {
		view.Attr("editor-body", "class", "pencode-editor-body")
	}
	if m.bottom.active == pencodePanelSourceControl {
		m.renderSourceControl(&s.panelView)
	}
	// Retain the hidden panel so reopening it reuses DOM nodes, controls and
	// native event targets instead of mounting the repository again.
	if s.panelView.used != 0 {
		view.Keyed("source-pane", s.panelView.nodes())
	}
	m.renderSourceOverlay(view, s)
}

func (m *workspaceModel) renderSourceOverlay(view *htmlui.View, s *pencodeSourceControl) {
	b := &s.overlayView
	b.reset()
	if s.history.menu && m.bottom.active == pencodePanelSourceControl {
		m.renderLocalHistoryMenu(b)
	} else if s.MenuOpen && (m.bottom.active == pencodePanelSourceControl || s.menuCompare != "" && s.menuCompare == s.Active) {
		m.renderSourceMenu(b)
	}
	if s.BranchMenuOpen && m.bottom.active == pencodePanelSourceControl {
		m.renderSourceBranches(b)
	}
	if s.Prompt != "" || s.Notice != "" {
		m.renderSourcePrompt(b)
		view.Attr("content", "disabled", "")
	} else if tab := s.graphDialog(); tab != nil {
		tab.graph.renderPicker(m, b)
		view.Attr("content", "disabled", "")
	}
	view.Keyed("source-overlay", b.nodes())
}

func (m *workspaceModel) syncSourceScroll(world *module.Content) {
	s := m.sourceState()
	tab := s.activeTab()
	if world == nil || tab == nil || s.RestoreScroll {
		return
	}
	if tab.branches != nil {
		if m.syncCompareScroll(world, tab.branches, false) {
			m.sourceChanged()
		}
		return
	}
	if !tab.textDiff() {
		return
	}
	var scrolls [2]*scene.UIScroll
	for side := range scrolls {
		scrolls[side] = m.diffScroll(world, side)
	}
	if tab.syncScroll(scrolls, false) && m.app != nil {
		m.app.RequestRender()
	}
	first := sourceFirstVisibleRow(tab.ScrollY)
	if first != tab.FirstRow {
		tab.FirstRow = first
		m.sourceChanged()
	}
}

// Runs after native wheel/drag input so newly visible rows paint in this frame.
func (m *workspaceModel) syncSourcePanelScroll(world *module.Content) bool {
	if world == nil || m.bottom.active != pencodePanelSourceControl {
		return false
	}
	graphChanged := m.syncSourceGraph(world)
	return m.syncSourceChangesScroll(world) || graphChanged
}

func (m *workspaceModel) syncSourceChangesScroll(world *module.Content) bool {
	s := m.sourceState()
	node, ok := world.HTMLNode(m.surface, "sc-changes-list")
	if !ok {
		return false
	}
	area, ok := node.ScrollContainer()
	if !ok {
		return false
	}
	scroll := world.Ref[scene.UIScroll](area)
	if scroll == nil || scroll.ViewportSize.Y() <= 0 {
		return false
	}
	s.changesHeight = scroll.ViewportSize.Y()
	if !s.restoreChanges {
		s.changesPosition = max(-scroll.Position.Y(), 0)
	}
	windows := s.changeRanges()
	moved := false
	if s.restoreChanges {
		moved = scroll.Position.Y() != -s.changesPosition
		scroll = world.Mut[scene.UIScroll](area)
		scroll.Position[1], scroll.Momentum[1] = -s.changesPosition, 0
		s.restoreChanges = false
	}
	return moved || windows != s.panelKey.Changes || s.changeRevision != s.panelKey.ChangeRevision
}

func (m *workspaceModel) bindSourceControls(world *module.Content) {
	s := m.sourceState()
	if s.Owner != m {
		s.Handlers = nil
		s.Owner = m
		s.BoundRevision = 0
		s.FocusedModal = ""
		s.FocusedTab = ""
	}
	if s.RenderRevision != s.BoundRevision {
		if s.Handlers == nil {
			s.Handlers = make(map[string]sourceClickBinding)
		}
		bound := false
		for _, builder := range []*sourceVNodeView{&s.view, &s.overlayView, &s.panelView, &s.toolsView, &s.branchView, &s.repositoryView} {
			for _, id := range builder.clicks {
				if node, ok := world.HTMLNode(m.surface, id); ok {
					binding := s.Handlers[id]
					binding.Revision = s.RenderRevision
					if binding.Node == node {
						s.Handlers[id] = binding
						continue
					}
					if binding.Handler == nil {
						binding.Handler = func(*htmlui.PointerEvent) { m.sourceClick(id, time.Now()) }
					}
					binding.Node = node
					s.Handlers[id] = binding
					node.OnClick(binding.Handler)
					bound = true
				}
			}
		}
		for id, binding := range s.Handlers {
			if binding.Revision != s.RenderRevision {
				delete(s.Handlers, id)
			}
		}
		s.BoundRevision = s.RenderRevision
		if bound {
			if err := world.SyncHTML(); err != nil {
				m.setActiveStatus(err.Error())
			}
		}
	}
	if s.RestoreMessage && m.bottom.active == pencodePanelSourceControl {
		// Native controls retain their edited value when the authored value changes.
		if entity, ok := world.HTMLControl(m.surface, "sc-message"); ok {
			world.SetControlValue(entity, s.CommitMessage)
			s.RestoreMessage = false
		}
	}
	if s.MessageFocus && m.bottom.active == pencodePanelSourceControl {
		// Switching between input and textarea mounts a new native field. Bind it
		// before focus so the UI records both keyboard focus and caret state.
		if err := world.SyncHTML(); err != nil {
			m.setActiveStatus(err.Error())
			return
		}
		if entity, ok := world.HTMLControl(m.surface, "sc-message"); ok && world.Focus(entity) {
			if field := world.Mut[engineui.TextField](entity); field != nil {
				field.Anchor, field.Caret = s.MessageAnchor, s.MessageCaret
			}
			s.MessageFocus = false
		}
	}
	m.focusSourceBranches(world)
	if s.BranchMenuOpen {
		return
	}
	if !s.visible() && !s.modal() {
		s.FocusedTab = ""
		return
	}
	if s.activeTab() == nil {
		s.FocusedTab = ""
	}
	key, focus := s.Prompt, "sc-prompt-confirm"
	if key == "delete-branch" || key == "force-delete-branch" {
		focus = "sc-prompt-cancel"
	}
	if key == "branch" || key == "tag" || key == "rename-branch" {
		focus = "sc-prompt-value"
	}
	if s.Notice != "" {
		key, focus = "notice", "sc-notice-close"
	} else if key == "" && s.graphDialog() != nil {
		key, focus = "graph-picker", "cg-cancel"
	}
	if key != s.FocusedModal {
		if key == "" {
			s.FocusedModal = ""
		} else if entity, ok := world.HTMLControl(m.surface, focus); ok {
			world.Focus(entity)
			s.FocusedModal = key
		}
	}
	if entity, ok := world.HTMLControl(m.surface, "sc-merge-result"); ok {
		if field := world.Mut[engineui.Textarea](entity); field != nil {
			field.CaptureTab, field.SelectTokens, field.Wrap = true, true, false
		}
		if font := world.Mut[htmlui.ControlTextFont](entity); font != nil {
			font.Font = m.codeFont()
		} else {
			_ = world.Insert(entity, htmlui.ControlTextFont{Font: m.codeFont()})
		}
		if tab := s.activeTab(); tab != nil && tab.Kind == "merge" {
			selection := tab.mergeSelection()
			reveal := selection.reveal && !s.modal() && len(selection.conflicts) > 0
			field := world.Mut[engineui.TextField](entity)
			// Setting a document-backed control updates Source and CommittedValue.
			if field.CommittedValue != tab.Result {
				world.SetControlValue(entity, tab.Result)
			}
			if s.FocusedTab != tab.Key && !s.modal() {
				world.Focus(entity)
				s.FocusedTab = tab.Key
			}
			if selection.reveal && !s.modal() {
				selection.reveal = false
				if len(selection.conflicts) > 0 {
					c := selection.conflicts[selection.index]
					caret := tab.textBuffer(tab.Result).RuneOffset(c.Start)
					world.Focus(entity)
					field = world.Mut[engineui.TextField](entity)
					field.Anchor, field.Caret, selection.caret = caret, caret, caret
				}
			} else if field.Focused && selection.caret != field.Caret && len(selection.conflicts) > 1 {
				selection.caret = field.Caret
				offset := field.Text().ByteOffset(field.Caret)
				i, inside := slices.BinarySearchFunc(selection.conflicts, offset, func(c sourceConflict, offset int) int {
					switch {
					case c.End <= offset:
						return -1
					case c.Start > offset:
						return 1
					default:
						return 0
					}
				})
				if inside && i != selection.index {
					selection.index = i
					m.sourceChanged()
				}
			}
			m.syncSourceMergePaint(world)
			if !m.syncMergeScroll(world, entity, tab, s.RestoreScroll, reveal) && reveal {
				selection.reveal = true
			}
			s.RestoreScroll = false
		}
	}
	if s.RestoreScroll {
		if tab := s.activeTab(); tab != nil && tab.branches != nil {
			if m.syncCompareScroll(world, tab.branches, true) {
				m.sourceChanged()
			}
		} else if tab.textDiff() {
			var scrolls [2]*scene.UIScroll
			for side := range scrolls {
				scrolls[side] = m.diffScroll(world, side)
			}
			if tab.syncScroll(scrolls, true) && m.app != nil {
				m.app.RequestRender()
			}
			if first := sourceFirstVisibleRow(tab.ScrollY); first != tab.FirstRow {
				tab.FirstRow = first
				m.sourceChanged()
			}
		}
		s.RestoreScroll = false
	}
	m.bindSourceDiffControls(world)
	m.syncSourceOverview(world)
	if tab := s.activeTab(); tab.textDiff() && (s.gutterTab != tab || s.gutterY != tab.ScrollY || s.gutterRevision != s.RenderRevision) {
		world.HTMLSetOffset(m.surface, "sc-diff-gutter-track", 0, tab.ScrollY)
		world.HTMLSetOffset(m.surface, "sc-code-left-gutter-track", 0, tab.ScrollY)
		world.HTMLSetOffset(m.surface, "sc-code-right-gutter-track", 0, tab.ScrollY)
		s.gutterTab, s.gutterY, s.gutterRevision = tab, tab.ScrollY, s.RenderRevision
	}
}

func (m *workspaceModel) sourceShortcut(world *module.Content, state *input.State, goos string) (bool, bool) {
	s := m.sourceState()
	if s.modal() {
		if m.uiKey(state, input.KeyEscape) {
			if s.Prompt == "" && s.Notice == "" {
				m.sourceAction("cg-cancel")
				return true, true
			}
			s.TabClose = nil
			s.Prompt, s.promptPicker = "", nil
			s.dismissNotice()
			s.FocusedModal, s.FocusedTab = "", ""
			return true, true
		}
		return true, false
	}
	if s.BranchMenuOpen {
		return true, m.sourceBranchShortcut(state)
	}
	if m.uiKey(state, input.KeyEscape) && s.history.menu {
		s.history.menu = false
		return true, true
	}
	if m.uiKey(state, input.KeyEscape) && s.MenuOpen {
		s.MenuOpen = false
		return true, true
	}
	if m.bottom.active == pencodePanelSourceControl && !s.MessageMultiline && !s.busy() && m.commandMatches("source-newline", state, goos) {
		if entity, ok := world.HTMLControl(m.surface, "sc-message"); ok {
			if field, ok := world.Get[engineui.TextField](entity); ok && field.Focused {
				start, end := min(field.Anchor, field.Caret), max(field.Anchor, field.Caret)
				first, last := pencodeSelectionBytes(field.Value, start, end)
				s.CommitMessage = field.Value[:first] + "\n" + field.Value[last:]
				s.MessageMultiline, s.MessageFocus = true, true
				s.MessageAnchor, s.MessageCaret = start+1, start+1
				return true, true
			}
		}
	}
	if !s.visible() {
		return false, false
	}
	if m.settings.Bindings[pencodeShortcutDefinitions[pencodeShortcutSave].id].matchesGlobal(world, state, goos) {
		if tab := s.activeTab(); tab != nil && tab.editable() {
			m.sourceAction("sc-save-diff")
		} else {
			m.sourceAction("sc-save-merge")
		}
		return true, true
	}
	if m.settings.Bindings[pencodeShortcutDefinitions[pencodeShortcutClose].id].matchesGlobal(world, state, goos) {
		m.sourceAction("sc-close-tab")
		return true, true
	}
	// Route history to the merge result while comparison tabs own the editor.
	for _, action := range []pencodeShortcutAction{pencodeShortcutUndo, pencodeShortcutRedo} {
		if !m.settings.Bindings[pencodeShortcutDefinitions[action].id].matchesGlobal(world, state, goos) {
			continue
		}
		if tab := s.activeTab(); tab != nil && tab.SubmoduleSummary == "" && (tab.Kind == "merge" || tab.editable()) && !s.busy() && !m.findInputFocused(world) {
			if entity, ok := world.HTMLControl(m.surface, "sc-code-left-input"); ok {
				if field, ok := world.Get[engineui.TextField](entity); ok && field.Focused {
					return true, false
				}
			}
			return true, tab.undoResult(action == pencodeShortcutRedo)
		}
		return true, false
	}
	return false, false
}

func (m *workspaceModel) sourceCloseBlocked(project *pencodeProject) bool {
	for _, p := range m.projects {
		if project != nil && project != p {
			continue
		}
		s := &p.sourceControl
		if m.pollSourceResult(s, p) {
			m.sourceChanged()
		}
		if s.unsavedRepositories() || len(s.repositoryJobs) != 0 || s.Done != nil && s.JobKind.writesRepository() {
			m.activateProject(p)
			if s.unsavedRepositories() {
				s.Notice = m.tr("差异或合并编辑标签中有未保存的修改，请保存或关闭这些标签后再关闭项目或窗口。")
			} else {
				s.Notice = m.tr("Git 正在修改仓库，请等待操作完成后再关闭项目或窗口。")
			}
			m.sourceChanged()
			return true
		}
	}
	return false
}

func (m *workspaceModel) sourcePathDirty(name string) bool {
	full := filepath.Join(m.sourceState().Snapshot.Repository.Root, filepath.FromSlash(name))
	for _, p := range m.projects {
		relative, err := filepath.Rel(p.Path, full)
		if err == nil {
			if file := p.Files[filepath.ToSlash(relative)]; file != nil && file.Dirty {
				return true
			}
		}
	}
	return false
}

func (s *pencodeSourceControl) graphWindow() []sourceCommit {
	start := min(s.GraphFirst, len(s.Snapshot.Commits))
	count := s.GraphVisible
	if count == 0 {
		count = 24
	}
	return s.Snapshot.Commits[start:min(len(s.Snapshot.Commits), start+count)]
}
func (m *workspaceModel) loadSourceHistory() {
	s := m.sourceState()
	if s.Done != nil || !s.Snapshot.HasMore || s.Snapshot.HistoryRefs == "" {
		return
	}
	r, refs, offset, graph := s.Snapshot.Repository, s.Snapshot.HistoryRefs, len(s.Snapshot.Commits), s.Snapshot.Graph
	m.sourceJob(sourceQuery, func() sourceResult {
		page, err := r.historyPage(refs, offset, sourceHistoryPageSize, graph)
		return sourceResult{Page: &page, PageRefs: refs, PageOffset: offset, Err: err}
	})
}
func (m *workspaceModel) syncSourceGraph(world *module.Content) bool {
	s := m.sourceState()
	node, ok := world.HTMLNode(m.surface, "sc-graph")
	if !ok {
		return false
	}
	entity, ok := node.ScrollContainer()
	if !ok {
		return false
	}
	scroll := world.Ref[scene.UIScroll](entity)
	if scroll == nil || scroll.ViewportSize.Y() <= 0 {
		return false
	}
	// A new history or resized file list must paint at its restored offset.
	moved := false
	if s.RestoreGraph {
		moved = scroll.Position.Y() != s.GraphScrollY
		scroll = world.Mut[scene.UIScroll](entity)
		scroll.Position[1], scroll.Momentum[1] = s.GraphScrollY, 0
		s.RestoreGraph = false
	}
	changed := s.updateGraphWindow(scroll.Position.Y(), scroll.ViewportSize.Y()) || moved
	if s.Done == nil && !s.modal() && s.Snapshot.HasMore && -s.GraphScrollY+scroll.ViewportSize.Y() >= float32(s.graphOffset(len(s.Snapshot.Commits))-64) {
		m.loadSourceHistory()
		return true
	}
	return changed
}
