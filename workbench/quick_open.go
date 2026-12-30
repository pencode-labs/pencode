package workbench

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/client"
)

var pencodeQuickRowRefs = [...]string{
	"quick-row-0", "quick-row-1", "quick-row-2", "quick-row-3",
	"quick-row-4", "quick-row-5", "quick-row-6", "quick-row-7",
}

var pencodeQuickLabelRefs = [...]string{
	"quick-label-0", "quick-label-1", "quick-label-2", "quick-label-3",
	"quick-label-4", "quick-label-5", "quick-label-6", "quick-label-7",
}

var pencodeQuickPathRefs = [...]string{
	"quick-path-0", "quick-path-1", "quick-path-2", "quick-path-3",
	"quick-path-4", "quick-path-5", "quick-path-6", "quick-path-7",
}

var pencodeQuickIconRefs = [...]string{
	"quick-icon-0", "quick-icon-1", "quick-icon-2", "quick-icon-3",
	"quick-icon-4", "quick-icon-5", "quick-icon-6", "quick-icon-7",
}

func pencodeQuickLocation(query string) (string, int) {
	if colon := strings.LastIndexByte(query, ':'); colon >= 0 {
		if line, err := strconv.Atoi(query[colon+1:]); err == nil && line > 0 {
			return query[:colon], line
		}
	}
	return query, 0
}

func pencodeLineCaret(content string, line int) int {
	caret := 0
	for _, char := range content {
		if line <= 1 {
			break
		}
		caret++
		if char == '\n' {
			line--
		}
	}
	return caret
}

func (model *workspaceModel) openQuickOpen() {
	if model.activeProjectState() == nil && len(model.entries) == 0 {
		return
	}
	model.drawer.tools = false
	model.setDrawer(true)
	model.quickOpen = true
	model.quickNeedsFocus = true
	model.quickCount = -1
	model.quickIndex = 0
	model.settingsOpen = false
	if model.market != nil {
		model.market.open = false
	}
	if model.session != nil && model.session.connection != nil {
		model.session.connection.open, model.session.connection.formOpen = false, false
	}
	model.findOpen = false
	model.clearFindCache()
	model.findNeedsFocus = false
	model.refreshQuickMatches()
}

func (model *workspaceModel) closeQuickOpen(world *module.Content) {
	model.quickOpen = false
	model.quickNeedsFocus = false
	if world != nil && model.activeFile() != nil && world.IsAlive(model.editor.control) {
		world.Focus(model.editor.control)
	}
}

type pencodeQuickJob struct {
	backend         *client.Client
	project         *pencodeProject
	history         [pencodeQuickHistoryLimit]string
	query           string
	index, revision uint64
	historyCount    int
}
type pencodeQuickResult struct {
	err   error
	paths []string
	job   pencodeQuickJob
}

func (model *workspaceModel) pollQuickMatches() bool {
	if model.quickWorker == nil {
		return false
	}
	changed := false
	model.quickWorker.poll(func(result *pencodeQuickResult) {
		if result.job.revision != model.quickRevision || result.job.project != model.activeProjectState() || result.job.project.index != result.job.index || result.job.query != model.quickCachedQuery {
			return
		}
		model.quickApplied = result.job.revision
		clear(model.quickMatches[:])
		model.quickCount = 0
		if result.err != nil {
			model.setActiveStatus("搜索文件失败：" + result.err.Error())
		} else {
			for _, name := range result.paths {
				if model.canOpenFile(name) {
					model.quickMatches[model.quickCount] = name
					model.quickCount++
					if model.quickCount == len(model.quickMatches) {
						break
					}
				}
			}
		}
		model.quickIndex = min(model.quickIndex, max(0, model.quickCount-1))
		changed = true
	})
	return changed
}
func (model *workspaceModel) newPathSearchWorker(quickOpen bool) (*latestWorker[pencodeQuickJob, pencodeQuickResult], context.CancelFunc) {
	workerCtx, stop := context.WithCancel(context.Background())
	worker := newLatestWorker(func(job pencodeQuickJob, result *pencodeQuickResult) bool {
		result.job = job
		ctx, cancel := context.WithTimeout(workerCtx, 10*time.Second)
		defer cancel()
		query, line := job.query, 0
		if quickOpen {
			query, line = pencodeQuickLocation(query)
		}
		result.paths, result.err = job.backend.SearchPaths(ctx, job.index, query, line == 0, job.history[:job.historyCount])
		return true
	}, func(result *pencodeQuickResult) { *result = pencodeQuickResult{} }, nil, model.backgroundWake())
	return worker, stop
}

func (model *workspaceModel) pathSearchJob(project *pencodeProject, query string, revision uint64) pencodeQuickJob {
	job := pencodeQuickJob{backend: project.backend, project: project, index: project.index, query: query, revision: revision}
	if model.session != nil && model.session.quickHistory != nil {
		key := project.historyKey
		if key == "" {
			key = project.Path
		}
		history := model.session.quickHistory
		for _, entry := range history.entries[:history.count] {
			if entry.project == key {
				job.history[job.historyCount] = entry.path
				job.historyCount++
			}
		}
	}
	return job
}

func (model *workspaceModel) refreshQuickMatches() {
	project := model.activeProjectState()
	if project == nil || project.index == 0 {
		model.quickCount = 0
		return
	}
	sameQuery := model.quickCachedQuery == model.quickQuery && model.quickProjectPath == project.Path && model.quickCount >= 0
	if sameQuery && model.quickSnapshot == project.index {
		return
	}
	if model.quickWorker == nil {
		model.quickWorker, model.quickCancel = model.newPathSearchWorker(true)
	}
	model.quickRevision++
	job := model.pathSearchJob(project, model.quickQuery, model.quickRevision)
	model.quickCachedQuery, model.quickProjectPath = model.quickQuery, project.Path
	model.quickSnapshot = project.index
	// Keep visible results selectable while file events refresh their index.
	if !sameQuery {
		clear(model.quickMatches[:])
		model.quickCount = 0
	}
	model.quickWorker.submit(job)
}
func (model *workspaceModel) closeQuickWorker() {
	if model.quickWorker != nil {
		model.quickCancel()
		model.quickWorker.close()
		model.quickWorker = nil
	}
}

func pencodeContainsFold(value, query string) bool {
	if query == "" {
		return true
	}
	for index := 0; index+len(query) <= len(value); index++ {
		if strings.EqualFold(value[index:index+len(query)], query) {
			return true
		}
	}
	return false
}

func (model *workspaceModel) advanceQuickMatch(step int) {
	model.refreshQuickMatches()
	if model.quickCount == 0 {
		return
	}
	model.quickIndex = (model.quickIndex + step + model.quickCount) % model.quickCount
}

func (model *workspaceModel) openQuickMatch(world *module.Content, index int) {
	model.refreshQuickMatches()
	if index < 0 || index >= model.quickCount {
		return
	}
	path := model.quickMatches[index]
	if directory, ok := strings.CutSuffix(path, "/"); ok {
		project := model.activeProjectState()
		model.cancelFileOpens()
		if model.sidebarHidden() {
			model.toggleSidebar()
		}
		project.tree.selection.set(directory)
		model.queueProjectTreeReveal(project, directory, true)
		model.finishQuickOpen(project, path)
		model.quickFocusEditor, model.quickTargetLine = false, 0
		return
	}
	_, line := pencodeQuickLocation(model.quickQuery)
	navigation := &fileNavigation{line: max(1, line), history: true, query: model.quickQuery}
	if err := model.requestFileOpen(model.activeProjectState(), path, false, true, navigation); err != nil {
		model.setActiveStatus(err.Error())
		return
	}
	setPencodeEditorValue(world, model.surface, model.activeContent())
}

func (m *workspaceModel) finishQuickOpen(p *pencodeProject, path string) {
	if m.session != nil && m.session.quickHistory != nil {
		key := m.projectPath
		if p != nil {
			key = p.historyKey
		}
		if err := m.session.quickHistory.remember(key, path); err != nil {
			m.setProjectStatus(p, m.tr("保存搜索历史失败：")+err.Error())
		}
	}
	m.quickOpen, m.quickNeedsFocus = false, false
	m.quickQuery = ""
	m.quickCount = -1
	if m.fontResources != nil {
		if control, ok := m.fontResources.HTMLControl(m.surface, "quick-open-query"); ok {
			m.fontResources.SetControlValue(control, "")
		}
	}
}

func (model *workspaceModel) handleQuickOpenEvent(context *module.ContentEventContext[appProps, appState]) bool {
	if context.Ref == "quick-open-query" && context.Event.Kind == htmlui.EventFocus {
		// Focus notifications can arrive after a result has already been opened.
		field, ok := context.World.Get[ui.TextField](context.Event.Target)
		if model.quickFocusEditor || model.revealProject != nil && model.revealDirectory || !ok || !field.Focused {
			return true
		}
	}
	if context.Ref == "open-quick-search" || context.Ref == "quick-open-query" && context.Event.Kind != htmlui.EventInput {
		if !model.quickOpen {
			model.openQuickOpen()
		}
		return true
	}
	if context.Ref == "quick-open-query" {
		model.quickQuery = context.Event.Value
		model.quickIndex = 0
		if model.quickOpen {
			model.refreshQuickMatches()
		} else {
			model.openQuickOpen()
		}
		return true
	}
	for index, ref := range pencodeQuickRowRefs {
		if context.Ref == ref {
			model.openQuickMatch(context.World, index)
			return true
		}
	}
	return false
}

func (model *workspaceModel) focusQuickControls(world *module.Content, surface ecs.Entity) {
	if model.quickFocusEditor && !model.textEditorActive() {
		model.quickFocusEditor, model.quickTargetLine = false, 0
	}
	if model.quickFocusEditor && model.editor.file == model.activeFile() && world.IsAlive(model.editor.control) && world.Focus(model.editor.control) {
		model.quickFocusEditor = false
		if model.quickTargetLine > 0 {
			caret := pencodeLineCaret(model.activeContent(), model.quickTargetLine)
			if field := world.Mut[ui.TextField](model.editor.control); field != nil {
				field.Caret, field.Anchor = caret, caret
			}
			model.revealEditorCaret(world, caret)
			model.editor.navigationPaint.mark(model.activeFile(), caret, caret)
			model.quickTargetLine = 0
		}
	}
	if !model.quickNeedsFocus || !model.quickOpen {
		return
	}
	entity, ok := world.HTMLControl(surface, "quick-open-query")
	if !ok {
		return
	}
	// Newly mounted DOM controls must bind their native text fields before focus.
	if !world.Has[ui.TextField](entity) {
		if err := world.SyncHTML(); err != nil {
			return
		}
		entity, ok = world.HTMLControl(surface, "quick-open-query")
		if !ok || !world.Has[ui.TextField](entity) {
			return
		}
	}
	if world.Focus(entity) {
		model.quickNeedsFocus = false
	}
}
