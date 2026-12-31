package workbench

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/extensions"
)

type pencodeTabScroll struct {
	file                        *openFile
	extension                   *pencodeExtensionSurface
	project                     *pencodeProject
	terminal                    *pencodeTerminal
	sourceKey                   string
	area                        ecs.Entity
	viewportWidth, contentWidth float32
}

// Reveal only after selection or geometry changes, so manually scrolling away
// from the active tab keeps its position on subsequent frames.
func (model *workspaceModel) syncTabScroll(world *module.Content) {
	viewportNode, ok := world.HTMLNode(model.surface, "tabs")
	if !ok {
		return
	}
	area, ok := viewportNode.ScrollContainer()
	if !ok {
		model.tabScroll = pencodeTabScroll{}
		return
	}
	scroll := world.Mut[scene.UIScroll](area)
	if scroll == nil {
		return
	}
	next := pencodeTabScroll{area: area, file: model.activeFile(), extension: model.actions.ui.editor, project: model.activeProjectState(), viewportWidth: scroll.ViewportSize.X(), contentWidth: scroll.ContentSize.X()}
	s := model.sourceState()
	if s.Active != "" {
		next.sourceKey = s.Active
	}
	current := model.storedView(next.project)
	if current.restoreTabPosition {
		current.restoreTabPosition = false
		scroll.Position[0] = min(0, max(current.tabPosition, scroll.ViewportSize.X()-scroll.ContentSize.X()))
		scroll.Momentum[0] = 0
	} else if model.tabScroll == next {
		return
	}
	model.tabScroll = next
	if g := model.editorGroups(); g != nil && g.main.style != "" && !model.isCurrentTab(g.main.tab) {
		return
	}
	id := "active-tab"
	if next.sourceKey != "" {
		id = "sc-tab-group:" + next.sourceKey
	}
	model.revealTab(world, viewportNode, id, scroll)
}

func (model *workspaceModel) syncProjectTabScroll(world *module.Content) {
	node, ok := world.HTMLNode(model.surface, "project-tabs")
	if !ok {
		return
	}
	area, ok := node.ScrollContainer()
	if !ok {
		model.projectTabScroll = pencodeTabScroll{}
		return
	}
	scroll := world.Mut[scene.UIScroll](area)
	if scroll == nil {
		return
	}
	next := pencodeTabScroll{area: area, project: model.activeProjectState(), viewportWidth: scroll.ViewportSize.X(), contentWidth: scroll.ContentSize.X()}
	if model.projectTabScroll == next {
		return
	}
	model.projectTabScroll = next
	model.revealTab(world, node, "active-project-tab", scroll)
}

func (model *workspaceModel) revealTab(world *module.Content, viewportNode htmlui.Node, id string, scroll *scene.UIScroll) {
	tabNode, tabOK := world.HTMLNode(model.surface, id)
	if !tabOK {
		return
	}
	viewport, viewportOK := viewportNode.Bounds()
	tab, tabOK := tabNode.Bounds()
	if !viewportOK || !tabOK {
		return
	}
	// Bounds are unscrolled layout coordinates; use the smallest displacement
	// that fits the tab, aligning its start if it exceeds the viewport width.
	left := tab.X - viewport.X
	position := max(scroll.Position.X(), scroll.ViewportSize.X()-left-tab.Width)
	position = min(position, -left)
	position = min(max(position, -max(scroll.ContentSize.X()-scroll.ViewportSize.X(), 0)), 0)
	if position != scroll.Position.X() {
		scroll.Position[0], scroll.Momentum[0] = position, 0
		model.app.RequestRender()
	}
}

// Native horizontal/diagonal wheel input stays with UIScroll. A vertical-only
// mouse wheel over the tab strip moves the horizontal content instead.
func (model *workspaceModel) updateTabWheel(world *module.Content, state *input.State) {
	pointer := state.Pointer()
	if pointer.WheelY == 0 || pointer.WheelX != 0 || model.screen != pencodeWorkspace || model.settingsOpen || model.quickOpen || model.closing.action != pencodeCloseNone || model.fileContext.dialog != "" {
		return
	}
	zoom := max(float32(model.settings.Zoom)/100, .01)
	x, y := pointer.X/zoom, pointer.Y/zoom
	if model.fileContext.open && model.pointerInsideRefs(world, x, y, []string{"file-context"}) ||
		model.languageUI.contextOpen && model.pointerInsideRefs(world, x, y, []string{"lsp-context", "lsp-context-submenu"}) ||
		model.market != nil && model.market.open && model.pointerInsideRefs(world, x, y, []string{"marketplace-panel"}) || model.terminalView.context.open || model.tabContext.open {
		return
	}
	var area ecs.Entity
	if model.pointerInsideRefs(world, x, y, []string{"project-tabs"}) {
		area = model.projectTabScroll.area
	} else if model.pointerInsideRefs(world, x, y, []string{"tabs"}) {
		area = model.tabScroll.area
	} else if model.bottom.active == pencodePanelTerminal && model.pointerInsideRefs(world, x, y, []string{"terminal-tabs"}) {
		area = model.terminalView.tabScroll.area
	} else {
		return
	}
	scroll := world.Mut[scene.UIScroll](area)
	if scroll == nil || !scroll.Horizontal || scroll.DisableInput {
		return
	}
	position := min(max(scroll.Position.X()+pointer.WheelY*scroll.WheelStep, -max(scroll.ContentSize.X()-scroll.ViewportSize.X(), 0)), 0)
	if position != scroll.Position.X() {
		scroll.Position[0], scroll.Momentum[0] = position, 0
		model.app.RequestRender()
	}
}

func pinProjectFile(project *pencodeProject, relative string) {
	if file := project.Files[relative]; file != nil {
		file.Preview = false
	}
	if project.PreviewPath == relative {
		project.PreviewPath = ""
	}
}

func (model *workspaceModel) fileDoubleClick(component ecs.Entity, now time.Time) bool {
	double := model.lastFileClick == component && !model.lastFileClickAt.IsZero() && now.Sub(model.lastFileClickAt) <= 500*time.Millisecond
	model.lastFileClick, model.lastFileClickAt = component, now
	if double {
		model.lastFileClick = 0
	}
	return double
}

type pencodeCloseAction uint8

const (
	pencodeCloseNone pencodeCloseAction = iota
	pencodeCloseTab
	pencodeCloseOtherTabs
	pencodeCloseRightTabs
	pencodeCloseSavedTabs
	pencodeCloseAllTabs
	pencodeCloseProject
	pencodeCloseWindow
	pencodeSaveUntitled
)

type pencodeCloseTarget struct {
	project *pencodeProject
	file    *openFile
}

type pencodeCloseRequest struct {
	project          *pencodeProject
	lifecyclePending map[*extensions.ActionSession]bool
	savePath         string
	directory        string
	progress         string
	path             string
	error            string
	targets          []pencodeCloseTarget
	editorTabs       []pencodeEditorTab
	index            int
	saveID           uint64
	needsFocus       bool
	action           pencodeCloseAction
}

// Collect the dirty files once. Project/window closure only happens after all
// decisions, so cancelling a later prompt also preserves earlier discarded edits.
func (model *workspaceModel) beginClose(action pencodeCloseAction, project *pencodeProject, relative string) bool {
	if model.fileCloseBlocked(action, project) {
		model.fileClose = pencodeCloseRequest{action: action, project: project, path: relative}
		model.setActiveStatus(model.tr("正在等待文件操作完成后关闭…"))
		return false
	}
	if action >= pencodeCloseProject && model.sourceCloseBlocked(project) {
		return false
	}
	// A pending extension reply may still turn a clean file dirty. Keep it
	// open until the host has received those edits before collecting targets.
	for file, document := range model.customDocuments {
		if !document.busy() {
			continue
		}
		if action == pencodeCloseWindow || document.project == project && (action == pencodeCloseProject || tabCloseIncludes(action, project, relative, file)) {
			model.customClose = pencodeCloseRequest{action: action, project: project, path: relative}
			model.setActiveStatus(model.tr("正在等待编辑工具完成操作…"))
			return false
		}
	}
	if model.closing.action != pencodeCloseNone || model.beginExtensionClose(action, project, relative) {
		return false
	}
	return !model.promptUnsavedChanges(action, project, relative)
}

func (model *workspaceModel) promptUnsavedChanges(action pencodeCloseAction, project *pencodeProject, relative string) bool {
	request := &model.closing
	request.targets = request.targets[:0]
	if action == pencodeCloseTab {
		files := model.files
		if project != nil {
			files = project.Files
		}
		if file := files[relative]; file != nil && file.Dirty {
			request.targets = append(request.targets, pencodeCloseTarget{project, file})
		}
	} else if action < pencodeCloseProject {
		for _, path := range project.Tabs {
			if file := project.Files[path]; file != nil && file.Dirty && tabCloseIncludes(action, project, relative, file) {
				request.targets = append(request.targets, pencodeCloseTarget{project, file})
			}
		}
	} else if action == pencodeCloseProject {
		model.collectCloseTargets(project)
	} else if len(model.projects) > 0 {
		for _, candidate := range model.projects {
			model.collectCloseTargets(candidate)
		}
	} else {
		for _, path := range model.tabs {
			if file := model.files[path]; file != nil && file.Dirty {
				request.targets = append(request.targets, pencodeCloseTarget{file: file})
			}
		}
	}
	if len(request.targets) == 0 {
		return false
	}
	request.action, request.project, request.path = action, project, relative
	request.index = 0
	model.settingsOpen, model.quickOpen = false, false
	model.capturingShortcut, model.quickNeedsFocus, model.findNeedsFocus = false, false, false
	model.quickFocusEditor = false
	model.showCloseTarget()
	return true
}

func (model *workspaceModel) collectCloseTargets(project *pencodeProject) {
	if project == nil {
		return
	}
	for _, relative := range project.Tabs {
		if file := project.Files[relative]; file != nil && file.Dirty {
			model.closing.targets = append(model.closing.targets, pencodeCloseTarget{project, file})
		}
	}
}

func (model *workspaceModel) requestWindowClose() bool {
	ready := model.beginClose(pencodeCloseWindow, nil, "")
	if ready {
		model.session.forgetWindow(model)
	}
	if ready && model.session != nil && model.session.updates != nil && model.session.updates.requested {
		model.session.updates.approved = true
	}
	return ready
}

func (model *workspaceModel) showCloseTarget() {
	request := &model.closing
	target := request.targets[request.index]
	location := target.file.Path
	if target.project != nil && !filepath.IsAbs(location) && !path.IsAbs(location) {
		location = path.Join(target.project.Name, location)
	}
	request.directory = path.Dir(location)
	if request.directory == "." {
		request.directory = ""
	}
	if model.namingUntitled() {
		request.savePath = target.file.Name + ".txt"
		request.directory = fmt.Sprintf(model.tr("保存位置：%s"), target.project.Path)
	}
	if len(request.targets) > 1 {
		request.progress = fmt.Sprintf("%d / %d", request.index+1, len(request.targets))
	}
	request.error = ""
	request.needsFocus = true
}

func (model *workspaceModel) clearCloseRequest() {
	if model.session != nil && model.session.updates != nil {
		model.session.updates.requested = false
	}
	targets := model.closing.targets
	clear(targets)
	model.closing = pencodeCloseRequest{targets: targets[:0]}
	model.quickFocusEditor = true
}

func (model *workspaceModel) resolveClose(save bool) {
	request := &model.closing
	if len(request.targets) == 0 || request.saveID != 0 {
		return
	}
	if save {
		target := request.targets[request.index]
		var job *fileIOJob
		var err error
		if target.file.untitled() {
			job, err = model.saveUntitled(target, request.savePath)
		} else {
			job, err = model.requestFileSave(target.project, target.file)
		}
		if err != nil {
			request.error = err.Error()
			return
		}
		request.saveID = job.id
		request.error = model.tr("正在保存…")
		return
	}

	request.index++
	if request.index < len(request.targets) {
		model.showCloseTarget()
		return
	}
	model.finishClose()
}

func (model *workspaceModel) finishClose() {
	request := &model.closing
	action, project, relative := request.action, request.project, request.path
	editorTabs := request.editorTabs
	if action == pencodeCloseWindow {
		model.session.forgetWindow(model)
	}
	if action == pencodeCloseWindow && model.session != nil && model.session.updates != nil && model.session.updates.requested {
		model.session.updates.approved = true
	}
	model.clearCloseRequest()
	if editorTabs != nil {
		model.finishEditorClose(editorTabs)
		return
	}
	switch action {
	case pencodeCloseTab:
		if project != nil {
			model.discardProjectTab(project, relative)
		} else {
			model.discardTab(relative)
		}
	case pencodeCloseProject:
		model.discardProject(project)
	case pencodeCloseOtherTabs, pencodeCloseRightTabs, pencodeCloseSavedTabs, pencodeCloseAllTabs:
		model.discardProjectTabs(action, project, relative)
	case pencodeCloseWindow:
		if model.app != nil && model.app.Context != nil {
			model.app.RequestClose()
		}
	}
}

func tabCloseIncludes(action pencodeCloseAction, project *pencodeProject, path string, file *openFile) bool {
	switch action {
	case pencodeCloseTab:
		return file.Path == path
	case pencodeCloseOtherTabs:
		return file.Path != path
	case pencodeCloseRightTabs:
		anchor := slices.Index(project.Tabs, path)
		return anchor >= 0 && slices.Index(project.Tabs, file.Path) > anchor
	case pencodeCloseSavedTabs:
		return !file.Dirty
	case pencodeCloseAllTabs:
		return true
	}
	return false
}

func (m *workspaceModel) closeProjectTabs(action pencodeCloseAction, project *pencodeProject, path string) {
	if project == nil || m.closing.action != pencodeCloseNone {
		return
	}
	if action == pencodeCloseTab {
		m.closeProjectTab(project, path)
	} else if m.beginClose(action, project, path) {
		m.discardProjectTabs(action, project, path)
	}
}

func (m *workspaceModel) discardProjectTabs(action pencodeCloseAction, project *pencodeProject, path string) {
	for i := len(project.Tabs) - 1; i >= 0; i-- {
		if file := project.Files[project.Tabs[i]]; file != nil && tabCloseIncludes(action, project, path, file) {
			m.discardProjectTab(project, file.Path)
		}
	}
}

func (model *workspaceModel) handleCloseDialogEvent(world *module.Content, ref, value string) {
	if len(model.closing.targets) == 0 {
		return
	}
	switch ref {
	case "save-as-path":
		model.closing.savePath = value
		model.closing.error = ""
		return
	case "close-confirm":
		model.resolveClose(model.namingUntitled())
	case "close-cancel":
		model.clearCloseRequest()
	default:
		return
	}
	setPencodeEditorValue(world, model.surface, model.activeContent())
}

func (model *workspaceModel) renderCloseDialog(view *htmlui.View) {
	request := &model.closing
	setPanelVisible(view, "close-dialog", len(request.targets) != 0)
	if request.action == pencodeCloseNone {
		view.RemoveAttr("content", "disabled")
	} else {
		view.Attr("content", "disabled", "")
	}
	if len(request.targets) == 0 {
		return
	}

	file := request.targets[request.index].file
	name := path.Base(file.Path)
	icon := model.fileIcons.source(name, false)
	if icon == "" {
		icon = "icons/file-text.svg"
	}
	view.Attr("close-file-icon", "src", model.themedIcon(icon, "icon.foreground"))
	view.Text("close-file-name", name)
	view.Text("close-directory", request.directory)
	setPanelVisible(view, "close-directory", request.directory != "")
	view.Text("close-progress", request.progress)
	setPanelVisible(view, "close-progress", request.progress != "")

	naming := model.namingUntitled()
	title, confirm := "未保存的更改", "不保存"
	setPanelVisible(view, "close-naming", naming)
	if naming {
		view.Event("save-as-path", htmlui.EventInput)
		view.Attr("save-as-path", "value", request.savePath)
		title, confirm = "另存为", "保存"
	}
	view.Text("close-title", model.tr(title))
	view.Text("close-confirm", model.tr(confirm))
	view.Text("close-error", request.error)
	setPanelVisible(view, "close-error", request.error != "")
	view.Event("close-cancel", htmlui.EventClick)
	view.Event("close-confirm", htmlui.EventClick)
	if request.saveID != 0 {
		view.Attr("close-confirm", "disabled", "")
	} else {
		view.RemoveAttr("close-confirm", "disabled")
	}
}

func (model *workspaceModel) focusCloseDialog(world *module.Content, surface ecs.Entity) {
	if !model.closing.needsFocus {
		return
	}
	if model.namingUntitled() {
		control, ok := world.HTMLControl(surface, "save-as-path")
		if ok && world.Has[engineui.TextField](control) && world.Focus(control) {
			field := world.Mut[engineui.TextField](control)
			field.Anchor, field.Caret = 0, utf8.RuneCountInString(model.closing.savePath)
			model.closing.needsFocus = false
		}
		return
	}
	for entity, access := range world.Query[htmlui.Focusable]() {
		focusable := access.Get()
		if focusable.Owner == surface && focusable.ID == "close-cancel" && world.Focus(entity) {
			model.closing.needsFocus = false
			return
		}
	}
}

func fileTabID(project *pencodeProject, path string) string {
	if project != nil && project.Loose {
		return "file-tab:" + project.Path + ":" + path
	}
	return "file-tab:" + path
}
