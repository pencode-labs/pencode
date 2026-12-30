package workbench

import (
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/text/piecetree"
	"github.com/pencode-labs/pencode/protocol"
)

const localHistoryOpenPrefix = "sc-open:local-history:"
const localHistoryDayPrefix = "sc-local-day:"

type localHistoryRow struct {
	id, date, tooltip string
	version           protocol.FileVersion
}

type localHistory struct {
	loading                                  *fileIOJob
	collapsedDays                            map[string]bool
	git                                      *gitFileHistory
	rows                                     []localHistoryRow
	scope, err                               string
	selected                                 protocol.FileVersion
	revision                                 uint64
	expanded, directory, more, menu, refresh bool
}

func (h *localHistory) invalidate(files []protocol.FileEvent, reset bool) {
	if !h.expanded || h.refresh || h.git != nil {
		return
	}
	h.refresh = reset
	for _, f := range files {
		if h.scope == "" || f.Path == h.scope || h.directory && pencodeResourceContains(h.scope, f.Path) || f.Directory && pencodeResourceContains(f.Path, h.scope) {
			h.refresh = true
			break
		}
	}
}

func (m *workspaceModel) showFileHistory(p *pencodeProject, scope string, directory, git bool) {
	m.activateProject(p)
	if m.bottom.active != pencodePanelSourceControl {
		m.sourceAction("sc-toggle")
	}
	s := &p.sourceControl
	h := &s.history
	if h.loading != nil {
		h.loading.cancel()
	}
	if strings.HasPrefix(s.PendingOpen, localHistoryOpenPrefix) || strings.HasPrefix(s.PendingOpen, gitHistoryOpenPrefix) {
		s.PendingOpen, s.PendingPinned = "", false
	}
	s.RestoreGraph, s.restoreChanges = true, true
	*h = localHistory{scope: scope, expanded: true, directory: directory, revision: h.revision + 1}
	if git {
		h.git = &gitFileHistory{}
	}
	m.refreshFileHistory()
	m.sourceChanged()
}

func (m *workspaceModel) refreshFileHistory() {
	if m.sourceState().history.git != nil {
		m.loadGitHistory(gitHistoryQuery{})
	} else {
		m.loadLocalHistory(protocol.FileVersion{})
	}
}

func (m *workspaceModel) loadLocalHistory(before protocol.FileVersion) {
	p := m.activeProjectState()
	if p == nil {
		return
	}
	h := &p.sourceControl.history
	h.refresh = false
	j := &fileIOJob{kind: fileHistoryList, root: p.Path, project: p, relative: h.scope, directory: h.directory || h.scope == "", version: before}
	h.err = ""
	if err := m.submitFileIO(j); err != nil {
		h.err = err.Error()
	} else {
		h.loading = j
	}
	h.revision++
}

func (m *workspaceModel) acceptLocalHistory(r *fileIOResult) {
	j := r.job
	p := j.project
	h := &p.sourceControl.history
	if j.kind == fileHistoryRestore {
		if r.err != nil {
			m.setProjectStatus(p, r.err.Error())
			if h.git == nil {
				h.err = r.err.Error()
			}
		} else {
			if f := p.Files[j.version.Path]; f != nil {
				f.externalChanged = true
				m.reloadExternalFiles(p)
			}
			m.refreshResourceProject(p)
			p.sourceControl.RefreshPending = true
			if h.git == nil {
				h.refresh = h.expanded
			}
			m.setProjectStatus(p, fmt.Sprintf(m.tr("已恢复 %s"), j.version.Path))
		}
		h.revision++
		return
	}
	if h.loading != j {
		return
	}
	h.loading = nil
	h.revision++
	if r.err != nil {
		h.err = r.err.Error()
		return
	}
	if j.kind == fileGitHistory {
		h.git.accept(j.gitHistory, r.gitHistory)
		return
	}
	if j.version.Time == 0 {
		clear(h.rows)
		h.rows = h.rows[:0]
	}
	for _, version := range r.versions {
		id := localHistoryOpenPrefix + strconv.FormatUint(version.Time, 16) + ":" + url.PathEscape(version.Path)
		date := time.Unix(0, int64(version.Time)).Local().Format("2006-01-02 15:04:05.000")
		h.rows = append(h.rows, localHistoryRow{version: version, id: id, date: date, tooltip: version.Path + "\n" + date})
	}
	h.more = r.historyMore
}

func (m *workspaceModel) localHistoryAction(id string) {
	p := m.activeProjectState()
	if p == nil {
		return
	}
	h := &p.sourceControl.history
	switch id {
	case "sc-local-mode", "sc-local-git-mode":
		git := id == "sc-local-git-mode"
		if h.expanded && (h.git != nil) != git {
			m.showFileHistory(p, h.scope, h.directory, git)
		}
		return
	case "sc-local-more":
		if h.loading != nil {
			return
		}
		if g := h.git; g != nil && g.more {
			query := g.query
			query.offset = len(g.commits)
			m.loadGitHistory(query)
		} else if h.more && len(h.rows) != 0 {
			m.loadLocalHistory(h.rows[len(h.rows)-1].version)
		}
	case "sc-local-restore":
		if !h.menu || h.selected.Time == 0 {
			return
		}
		h.menu = false
		if m.historyTargetDirty(p, h.selected.Path) {
			h.err = m.tr("请先保存此文件的修改，再恢复历史版本。")
		} else if err := m.submitResourceIO(&fileIOJob{kind: fileHistoryRestore, project: p, root: p.Path, version: h.selected}); err != nil {
			h.err = err.Error()
		} else {
			h.err = ""
		}
	default:
		day, ok := strings.CutPrefix(id, localHistoryDayPrefix)
		if !ok {
			return
		}
		h.collapsedDays = togglePencodeFlag(h.collapsedDays, day)
		h.menu = false
	}
	h.revision++
}

func (m *workspaceModel) openLocalHistoryDiff(id string) {
	p := m.activeProjectState()
	if p == nil || !p.sourceControl.history.expanded {
		return
	}
	s := &p.sourceControl
	for _, row := range s.history.rows {
		if row.id != id {
			continue
		}
		s.history.selected = row.version
		s.history.revision++
		s.Selection++
		s.OpenID, s.OpenKey, s.OpenPinned = id, id, false
		r := sourceRepository{Root: p.Path, Backend: m.backend, Context: s.Context}
		var draft *piecetree.Snapshot
		if f := p.Files[row.version.Path]; f != nil && f.Dirty {
			if f.page.Paged || f.snapshot().Len() > protocol.FileComparisonLimit {
				s.Notice = "file exceeds the 2 MiB text comparison limit"
				return
			}
			snapshot := f.snapshot()
			draft = &snapshot
		}
		m.sourceJob(sourceQuery, func() sourceResult {
			before, err := r.Backend.ReadFileHistory(r.baseContext(), r.Root, row.version)
			if err != nil {
				return sourceResult{Err: err}
			}
			var current string
			if draft != nil {
				current = draft.String()
			} else {
				data, err := r.workFile(row.version.Path)
				if err != nil {
					return sourceResult{Err: err}
				}
				current = string(data)
			}
			tab := &sourceTab{Key: id, Kind: "local-history", Revision: row.date, Path: row.version.Path, Preview: true}
			tab, err = r.compareFile(tab, string(before), current)
			return sourceResult{Tab: tab, Err: err}
		})
		return
	}
}

func (m *workspaceModel) historyTargetDirty(project *pencodeProject, name string) bool {
	target := filepath.FromSlash(editorFilePath(project.Path, name))
	for _, p := range m.projects {
		key := externalTabPath(p.Path, target)
		if f := p.Files[key]; f != nil && (f.Dirty || m.resourceBusy(p, key)) {
			return true
		}
		s := &p.sourceControl
		if dirtyHistoryTab(s.Snapshot.Repository.Root, target, s.Tabs) {
			return true
		}
		for root, view := range s.RepositoryViews {
			if dirtyHistoryTab(root, target, view.Tabs) {
				return true
			}
		}
	}
	return false
}

func dirtyHistoryTab(root, target string, tabs []*sourceTab) bool {
	for _, tab := range tabs {
		if tab.Result != tab.Saved && filepath.FromSlash(editorFilePath(root, tab.Path)) == target {
			return true
		}
	}
	return false
}

func (m *workspaceModel) renderHistoryHeader(b *sourceVNodeView, h *localHistory) {
	scope, folder := h.scope, h.directory
	if scope == "" {
		scope, folder = filepath.Base(m.projectPath), true
	}
	parent, name := path.Split(scope)
	b.open("header", "header", "class", "sc-history-header")
	b.open("h2", "scope", "id", "sc-local-title", "class", "sc-history-scope", "title", scope)
	m.sourceFileIcon(b, "icon", name, folder, false)
	if parent != "" {
		b.text("span", "parent", strings.TrimSuffix(parent, "/"), "class", "sc-history-parent")
		m.sourceIcon(b, "separator", "chevron-right", "sc-history-separator")
	}
	b.text("span", "name", name, "class", "sc-repository-name")
	b.close()
	b.open("div", "modes", "class", "sc-history-modes", "role", "group", "aria-label", m.tr("历史"))
	mode := func(id, icon, label, title string, active bool) {
		b.open("button", id, "type", "button", "id", id, "aria-pressed", boolAttribute(active), "aria-controls", "sc-local-list", "aria-label", title, "title", title)
		m.sourceIcon(b, "icon", icon, "")
		b.text("span", "label", label)
		b.close()
	}
	mode("sc-local-git-mode", "git-commit", "Git", m.tr("Git 历史"), h.git != nil)
	mode("sc-local-mode", "history", m.tr("本地"), m.tr("本地历史"), h.git == nil)
	b.close()
	b.close()
}

func (m *workspaceModel) renderLocalHistory(b *sourceVNodeView) {
	h := &m.sourceState().history
	// Explicitly hide the retained section so a second layout for the
	// commit graph's container queries cannot leave history text painted.
	b.open("section", "local-history", "id", "sc-local-history", "class", "sc-local-history")
	if !h.expanded {
		b.attr("hidden", "")
		b.close()
		return
	}
	b.attr("aria-labelledby", "sc-view-local")
	m.renderHistoryHeader(b, h)
	b.open("div", "list", "id", "sc-local-list", "class", "sc-repositories-list", "aria-busy", strconv.FormatBool(h.loading != nil))
	if h.err != "" {
		b.text("p", "error", h.err, "class", "muted", "role", "status")
	} else if h.git == nil && len(h.rows) == 0 || h.git != nil && len(h.git.commits) == 0 {
		b.open("div", "empty", "class", "sc-history-empty", "role", "status")
		if h.loading != nil {
			b.text("span", "loading", m.tr("正在加载…"))
		} else if h.git != nil {
			m.sourceIcon(b, "icon", "git-commit", "")
			b.text("span", "label", m.tr("暂无 Git 提交"))
		} else {
			m.sourceIcon(b, "icon", "history", "")
			b.text("span", "label", m.tr("暂无本地历史"))
			b.text("span", "hint", m.tr("在编辑器中保存的版本会显示在这里。"), "class", "sc-history-hint")
		}
		b.close()
	}
	if h.git != nil {
		m.renderGitHistory(b, h)
		b.close()
		b.close()
		return
	}
	var day string
	var collapsed bool
	for _, row := range h.rows {
		date, clock, _ := strings.Cut(row.date, " ")
		if date != day {
			day = date
			collapsed = h.collapsedDays[day]
			b.open("h3", day, "class", "sc-local-day")
			b.open("button", "toggle", "id", localHistoryDayPrefix+day, "type", "button", "class", "sc-group-toggle", "aria-expanded", strconv.FormatBool(!collapsed))
			icon := "chevron-down"
			if collapsed {
				icon = "chevron-right"
			}
			m.sourceIcon(b, "arrow", icon, "")
			b.text("span", "label", day, "class", "sc-group-label")
			b.close()
			b.close()
		}
		if collapsed {
			continue
		}
		clock, _, _ = strings.Cut(clock, ".")
		m.renderLocalVersion(b, row, clock, h.selected == row.version)
	}
	if h.more {
		sourceButton(b, "sc-local-more", m.tr("加载更早的版本"), h.loading != nil)
	}
	b.close()
	b.close()
}

func (m *workspaceModel) renderLocalVersion(b *sourceVNodeView, row localHistoryRow, clock string, selected bool) {
	label := path.Base(row.version.Path)
	b.open("button", row.id, "id", row.id, "type", "button", "class", "sc-local-version", "aria-pressed", boolAttribute(selected), "title", row.tooltip)
	m.sourceFileIcon(b, "icon", label, false, false)
	b.open("span", "labels", "class", "sc-local-labels")
	b.open("span", "summary", "class", "sc-local-summary")
	b.text("span", "name", label, "class", "sc-repository-name")
	if clock != "" {
		b.text("span", "time", clock, "class", "sc-local-time")
	}
	b.close()
	b.text("span", "path", row.version.Path, "class", "sc-local-path")
	b.close()
	b.close()
}

func (m *workspaceModel) renderLocalHistoryMenu(b *sourceVNodeView) {
	s := m.sourceState()
	b.open("div", "local-menu", "id", "sc-local-menu", "class", "pencode-editor-context sc-context-menu", "role", "menu", "style", languagePopupStyle(s.MenuX, s.MenuY))
	if s.history.git != nil {
		b.attr("aria-label", m.tr("代码图谱"))
		b.button("sc-op:code-graph", m.tr("查看代码图谱"), "role", "menuitem")
	} else {
		b.attr("aria-label", m.tr("本地历史"))
		b.button("sc-local-restore", m.tr("恢复此版本"), "role", "menuitem")
	}
	b.close()
}

func (m *workspaceModel) updateLocalHistoryMenu(world *module.Content, state *input.State, x, y float32) bool {
	s := m.sourceState()
	h := &s.history
	if !h.expanded || m.bottom.active != pencodePanelSourceControl || s.modal() || !state.MousePressed(input.MouseRight) && !state.MousePressed(input.MouseLeft) {
		return false
	}
	if h.menu && m.pointerInsideRefs(world, x, y, []string{"sc-local-menu"}) {
		return false
	}
	changed := h.menu
	h.menu = false
	if !state.MousePressed(input.MouseRight) || !m.pointerInsideRefs(world, x, y, []string{"sc-local-list"}) {
		return changed
	}
	list, _ := world.HTMLNode(m.surface, "sc-local-list")
	var offset float32
	if entity, ok := list.ScrollContainer(); ok {
		if scroll := world.Ref[scene.UIScroll](entity); scroll != nil {
			offset = scroll.Position.Y()
		}
	}
	count := len(h.rows)
	if h.git != nil {
		count = len(h.git.commits)
	}
	for i := range count {
		var id string
		if h.git != nil {
			id = h.git.commits[i].id
		} else {
			id = h.rows[i].id
		}
		node, ok := world.HTMLNode(m.surface, id)
		if !ok {
			continue
		}
		bounds, ok := node.Bounds()
		bounds.Y += offset
		if ok && languageRectContains(bounds, x, y) {
			root, _ := world.HTMLNode(m.surface, "pencode-root")
			area, _ := root.Bounds()
			s.MenuX, s.MenuY = max(0, min(x-area.X, area.Width-270)), max(0, min(y-area.Y, area.Height-45))
			s.MenuOpen, s.BranchMenuOpen = false, false
			h.menu = true
			if h.git != nil {
				s.MenuHash = strings.TrimPrefix(id, gitHistoryOpenPrefix)
			} else {
				h.selected = h.rows[i].version
			}
			h.revision++
			return true
		}
	}
	return changed
}
