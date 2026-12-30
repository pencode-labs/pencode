package workbench

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/actions"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

type pencodeActionState struct {
	theme      *pencodeTheme
	local      *actions.Registry
	extensions map[string]*extensions.ActionExtension
	baseline   map[string]pencodeActionBaseline
	file       *openFile
	owner      *workspaceModel
	fileName   string
	shortcuts  []pencodeActionShortcut
	rows       []pencodeActionProps
	snapshot   []peb.Action
	// Context references include the existing built-in items and visible actions.
	leftRefs, rightRefs []string
	pencodeProjectActions
	closeToken    uint64
	openWithCount int
	revision      uint64
}
type pencodeActionBaseline struct {
	editor *extensions.Editor
	action peb.Action
}

type pencodeActionProps struct {
	Model            *workspaceModel
	Ref, Icon, Style string
	Action           peb.Action
	Active           bool
}

var pencodeActionSlots = [...]string{"actions-statusbar", "actions-left-context", "actions-right-context", "actions-titlebar", "actions-open-with"}

func (model *workspaceModel) actionRegistry() *actions.Registry {
	if model.session != nil {
		return &model.session.Actions
	}
	if model.actions.local == nil {
		model.actions.local = &actions.Registry{}
	}
	return model.actions.local
}
func (model *workspaceModel) syncActions() bool {
	state := &model.actions
	file := model.activeFile()
	name := file.customEditorName()
	previous := state.revision
	state.snapshot, state.revision = model.actionRegistry().Snapshot(state.snapshot, state.revision)
	if previous == state.revision && state.theme == model.workbenchTheme && state.owner == model && state.file == file && state.fileName == name {
		return false
	}
	state.theme, state.owner, state.file, state.fileName = model.workbenchTheme, model, file, name
	state.openWithCount = 0
	clear(state.shortcuts)
	state.shortcuts = state.shortcuts[:0]
	clear(state.rows)
	state.rows = state.rows[:0]
	state.leftRefs = append(state.leftRefs[:0], pencodeFileContextRefs[:]...)
	state.rightRefs = append(state.rightRefs[:0], pencodeEditorContextRefs[:]...)
	for i, a := range state.snapshot {
		if a.Hidden || a.Location == peb.CompareWith {
			continue
		}
		if a.Location == peb.OpenWith {
			if name == "" || state.file.untitled() || editorMatch(&a, name) == 0 {
				continue
			}
			state.openWithCount++
			if a.Icon == "" {
				a.Icon = "icons/file-text.svg"
			}
		}
		if !a.Disabled {
			state.shortcuts = append(state.shortcuts, pencodeActionShortcut{index: i, binding: pencodeBindingChord(a.Shortcut)})
		}
		if a.Location == peb.Command {
			continue
		}
		ref := "action-" + a.ID
		icon := a.Icon
		if icon != "" {
			if a.IconColor != "" {
				icon += "?foreground=" + a.IconColor[1:]
			} else if model.workbenchTheme != nil {
				suffix := strings.TrimPrefix(model.themedIcon("icons/file-text.svg", "icon.foreground"), "icons/file-text.svg")
				icon += suffix
			}
		}
		style := ""
		if a.Color != "" {
			style = "color:" + a.Color
		}
		state.rows = append(state.rows, pencodeActionProps{Model: model, Action: a, Ref: ref, Icon: icon, Style: style})
		if a.Location == peb.LeftContextMenu {
			state.leftRefs = append(state.leftRefs, ref)
		}
		if a.Location == peb.RightContextMenu {
			state.rightRefs = append(state.rightRefs, ref)
		}
	}
	// A live removal or relocation must never leave a menu index out of range.
	model.fileContext.index = min(model.fileContext.index, max(0, len(state.leftRefs)-1))
	model.languageUI.contextIndex = min(model.languageUI.contextIndex, max(0, len(state.rightRefs)-1))
	return true
}
func (model *workspaceModel) fileContextRefs() []string {
	if model.actions.leftRefs != nil {
		return model.actions.leftRefs
	}
	return pencodeFileContextRefs[:]
}
func (model *workspaceModel) editorContextRefs() []string {
	if model.languageUI.contextGutter {
		return []string{gitAnnotationRef}
	}
	if model.actions.rightRefs != nil && !model.sourceState().visible() {
		return model.actions.rightRefs
	}
	return pencodeEditorContextRefs[:]
}
func (model *workspaceModel) renderActions(view *htmlui.View, definition *htmlui.Definition[pencodeActionProps, struct{}]) {
	model.syncActions()
	selected := model.fileEditor(model.activeFile())
	left, right := len(pencodeFileContextRefs), len(pencodeEditorContextRefs)
	for _, props := range model.actions.rows {
		switch props.Action.Location {
		case peb.OpenWith:
			if model.sourceState().visible() {
				continue
			}
			props.Active = selected != nil && selected.ID == props.Action.ID
		case peb.LeftContextMenu:
			props.Active = model.fileContext.index == left
			left++
		case peb.RightContextMenu:
			if model.sourceState().visible() {
				continue
			}
			props.Active = model.languageUI.contextGroup == 0 && model.languageUI.contextIndex == right
			right++
		}
		slot := pencodeActionSlots[props.Action.Location]
		if model.drawer.narrow && (props.Action.Location == peb.StatusBar || props.Action.Location == peb.TitleBarRight) {
			slot = "drawer-extensions"
		}
		view.AppendComponentChild(slot, componentKey(props.Action.ID), definition, props, struct{}{})
	}
}
func renderPencodeAction(context module.ContentRenderContext[pencodeActionProps, struct{}], view *htmlui.View) {
	props := context.Props
	a := props.Action
	view.Event("run", htmlui.EventClick)
	view.Attr("run", "id", props.Ref)
	label := a.Text
	if a.Tooltip != "" {
		label = a.Tooltip
	}
	view.Attr("run", "aria-label", label)
	view.Attr("run", "title", label)
	class := "pencode-action"
	if props.Active {
		class += " active"
	}
	view.Attr("run", "class", class)
	view.Attr("run", "style", props.Style)
	if a.Location == peb.LeftContextMenu || a.Location == peb.RightContextMenu {
		view.Attr("run", "role", "menuitem")
		view.Attr("run", "tabindex", "-1")
	}
	if a.Disabled {
		view.Attr("run", "disabled", "")
	} else {
		view.RemoveAttr("run", "disabled")
	}
	if a.Location == peb.OpenWith {
		view.Attr("run", "aria-pressed", strconv.FormatBool(props.Active))
	} else {
		view.RemoveAttr("run", "aria-pressed")
	}
	if a.Location == peb.OpenWith || a.Text == "" {
		view.Attr("text", "hidden", "")
	} else {
		view.RemoveAttr("text", "hidden")
		view.Text("text", a.Text)
	}
	if a.Icon == "" {
		view.Attr("icon", "hidden", "")
	} else {
		view.RemoveAttr("icon", "hidden")
		view.Attr("icon", "src", props.Icon)
		view.Attr("icon", "style", a.IconStyle)
	}
}
func handlePencodeAction(context *module.ContentEventContext[pencodeActionProps, struct{}]) {
	if context.Ref != "run" {
		return
	}
	model := context.Props.Model
	model.setDrawer(false)
	model.runAction(context.World, context.Props.Action.ID)
	markPencodeRootDirtyByModel(context.World, model)
}
func (model *workspaceModel) runAction(world *module.Content, id string) {
	model.invokeAction(world, id, "")
}

func (model *workspaceModel) updateStatusActionContext(world *module.Content, state *input.State) bool {
	if !state.MousePressed(input.MouseRight) {
		return false
	}
	pointer := state.Pointer()
	zoom := max(float32(model.settings.Zoom)/100, .01)
	x, y := pointer.X/zoom, pointer.Y/zoom
	for _, row := range model.actions.rows {
		a := row.Action
		if a.Location == peb.StatusBar && strings.HasPrefix(a.ID, "extensions/") && model.pointerInsideRefs(world, x, y, []string{row.Ref}) {
			return model.invokeAction(world, a.ID+peb.StatusBarContextMenuSuffix, a.ID)
		}
	}
	return false
}

func (model *workspaceModel) invokeAction(world *module.Content, id, anchor string) bool {
	var a *peb.Action
	for i := range model.actions.snapshot {
		if model.actions.snapshot[i].ID == id {
			a = &model.actions.snapshot[i]
			break
		}
	}
	if overlay := model.actions.ui.overlay; overlay != nil && overlay.ui.Kind == peb.Dialog {
		return false
	}
	if a == nil || a.Disabled || a.Hidden || anchor != "" && a.Location != peb.Command || model.closing.action != pencodeCloseNone || model.fileContext.dialog != "" {
		return false
	}
	c := peb.ActionContext{ID: id, ProjectPath: model.projectPath}
	if model.activePath != "" && !strings.HasPrefix(model.activePath, untitledPrefix) {
		c.Path = editorFilePath(model.projectPath, model.activePath)
	}
	if world != nil {
		if field, ok := world.Get[engineui.TextField](model.editor.control); ok {
			c.Caret, c.Anchor = uint32(max(0, field.Caret)), uint32(max(0, field.Anchor))
		}
	}
	switch a.Location {
	case peb.LeftContextMenu:
		if !model.fileContext.open || model.fileContext.project == nil {
			return false
		}
		c.ProjectPath = model.fileContext.project.Path
		c.Path = editorFilePath(c.ProjectPath, model.fileContext.path)
		c.Directory = model.fileContext.directory
		model.fileContext.open = false
	case peb.RightContextMenu:
		ui := &model.languageUI
		if !ui.contextOpen || ui.contextFile != model.activeFile() || ui.contextContent != model.activeSnapshot() {
			return false
		}
		c.Caret, c.Anchor = uint32(max(0, ui.contextCaret)), uint32(max(0, ui.contextAnchor))
		model.dismissLanguageContext()
	}
	if a.Location == peb.OpenWith {
		model.selectEditor(id)
		return true
	}
	model.captureExtensionAction(world, c, anchor)
	if err := model.actionRegistry().Run(c); err != nil {
		model.extensionFeedback = err.Error()
	}
	return true
}
func (model *workspaceModel) handleActionRef(world *module.Content, ref string) bool {
	if !strings.HasPrefix(ref, "action-") {
		return false
	}
	model.runAction(world, strings.TrimPrefix(ref, "action-"))
	return true
}
func (model *workspaceModel) importActions(extension *extensions.ActionExtension) {
	if extension == nil {
		return
	}
	state := &model.actions
	if state.extensions == nil {
		state.extensions = make(map[string]*extensions.ActionExtension)
	}
	if state.extensions[extension.ID] != nil {
		model.removeActions(extension.ID)
	}
	state.extensions[extension.ID] = extension
	model.startProjectActions(model.activeProjectState(), extension)
	for _, a := range extension.Actions {
		model.registerExtensionAction(a, extension.ID)
	}
}

func (model *workspaceModel) startProjectActions(project *pencodeProject, extension *extensions.ActionExtension) *extensions.ActionSession {
	group := model.projectActions(project)
	if group.sessions == nil {
		group.sessions = make(map[string]*extensions.ActionSession)
	}
	root := ""
	if project != nil {
		root = project.Path
	}
	scoped := *extension
	scoped.Output = model.projectOutput(project).Channel("Extension: " + extension.ID)
	session := scoped.Start(root, model.extensionSettingValues(extension.ID), model.backgroundWake())
	group.sessions[extension.ID] = session
	return session
}

func (model *workspaceModel) registerExtensionAction(a peb.Action, owner string) {
	prefix := "extensions/" + owner + "/"
	err := model.actionRegistry().Register(actions.Definition{Action: a, Run: func(c peb.ActionContext) error {
		m := model
		if model.session != nil && model.session.active != nil {
			m = model.session.active.model
		}
		p := m.activeProjectState()
		if c.ProjectPath != "" && (p == nil || p.Path != c.ProjectPath) {
			index := m.projectIndex(c.ProjectPath)
			if index < 0 {
				return fmt.Errorf("项目已关闭：%s", c.ProjectPath)
			}
			p = m.projects[index]
		}
		group := m.projectActions(p)
		session := group.sessions[owner]
		if session == nil && m.actions.extensions[owner] != nil {
			session = m.startProjectActions(p, m.actions.extensions[owner])
		}
		c.ID = strings.TrimPrefix(c.ID, prefix)
		if session == nil || !session.Submit(c) {
			return fmt.Errorf("扩展 action 暂时无法执行：%s", a.ID)
		}
		return nil
	}})
	if err != nil {
		model.extensionFeedback = err.Error()
	}
}
func (model *workspaceModel) removeActions(id string) {
	model.removeEditors("extensions/" + id + "/")
	model.clearExtensionUI(id)
	for _, group := range model.actionGroups {
		if session := group.sessions[id]; session != nil {
			session.Close()
			delete(model.closing.lifecyclePending, session)
		}
		delete(group.sessions, id)
		for key := range group.changes {
			if extensionOwner(key) == id {
				delete(group.changes, key)
			}
		}
	}
	for key := range model.actions.baseline {
		if extensionOwner(key) == id {
			delete(model.actions.baseline, key)
		}
	}
	delete(model.actions.extensions, id)
	model.actionRegistry().RemovePrefix("extensions/" + id + "/")
}
func (model *workspaceModel) closeActions() {
	clear(model.closing.lifecyclePending)
	model.clearExtensionUI("")
	for _, group := range model.actionGroups {
		for _, session := range group.sessions {
			session.Close()
		}
		clear(group.sessions)
		clear(group.changes)
	}
	clear(model.actions.extensions)
	clear(model.actions.baseline)
	model.actionRegistry().RemovePrefix("extensions/")
	model.actionRegistry().SetWake(nil)
}
func (model *workspaceModel) pollActions() bool {
	changed := false
	for project, group := range model.actionGroups {
		if model.pollProjectActions(project, group) {
			changed = true
		}
	}
	// Closing a project can remove an action group. Finish after polling them all
	// so the save prompt also includes edits made while extensions were replying.
	r := &model.closing
	if r.lifecyclePending != nil && len(r.lifecyclePending) == 0 {
		r.lifecyclePending = nil
		if !model.promptUnsavedChanges(r.action, r.project, r.path) {
			model.finishClose()
		}
		changed = true
	}
	return model.syncActions() || changed
}

func (model *workspaceModel) pollProjectActions(project *pencodeProject, group *pencodeProjectActions) bool {
	changed := false
	active := project == model.activeProjectState()
	for id, session := range group.sessions {
		if session == nil {
			continue
		}
		for range 16 {
			select {
			case result, ok := <-session.Results:
				if !ok {
					model.disconnectProjectActions(project, group, id, session)
					changed = active || changed
					goto nextSession
				}
				if result.Lifecycle != nil {
					if result.Lifecycle.Message != "" {
						model.logProjectOutput(project, "Extension: "+id, result.Lifecycle.Message)
					}
					if result.Token == model.actions.closeToken {
						delete(model.closing.lifecyclePending, session)
					}
					continue
				}
				if result.Err != nil {
					changed = true
					message := fmt.Sprintf(model.tr("扩展 %s action：%v"), id, result.Err)
					model.projectInteraction(project).extensionFeedback = message
					model.logProjectOutput(project, "Extension: "+id, "[ERROR] "+message)
					if result.Fatal {
						model.disconnectProjectActions(project, group, id, session)
						goto nextSession
					}
					continue
				}
				for source, data := range result.Icons {
					if model.extensionIcons == nil {
						model.extensionIcons = make(map[string][]byte)
					}
					model.extensionIcons[source] = data
				}
				if result.UI != nil {
					var retained *pencodeExtensionSurface
					ui := result.UI
					if ui.Kind == peb.EditorTab && ui.View != nil && !ui.Close {
						for _, surface := range group.ui.surfaces {
							if surface.owner == id && surface.ui.ID == ui.ID {
								retained = surface
								break
							}
						}
					}
					if err := model.applyProjectExtensionUI(project, id, session, *result.UI); err != nil {
						changed = true
						message := fmt.Sprintf(model.tr("扩展 %s UI：%v"), id, err)
						model.projectInteraction(project).extensionFeedback = message
						model.logProjectOutput(project, "Extension: "+id, "[ERROR] "+message)
					} else {
						if result.UI.View != nil && !result.UI.Close {
							for _, surface := range group.ui.surfaces {
								if surface.owner == id && surface.ui.ID == ui.ID {
									surface.images = model.replaceExtensionImages(surface.images, result.Assets)
									break
								}
							}
						}
						if active && (retained == nil || !model.refreshExtensionSurface(retained)) {
							changed = true
						}
					}
					continue
				}
				change := result.Change
				if group.changes == nil {
					group.changes = make(map[string]peb.ActionChange)
				}
				group.changes[change.Action.ID] = change
				if active {
					model.applyActionChange(id, session, change)
					changed = true
				}
			default:
				goto nextSession
			}
		}
		if len(session.Results) > 0 {
			if wake := model.backgroundWake(); wake != nil {
				wake()
			}
		}
	nextSession:
	}
	for _, surface := range group.ui.surfaces {
		surface.pollPathSearch()
	}
	return changed
}

func (model *workspaceModel) applyActionChange(id string, session *extensions.ActionSession, change peb.ActionChange) {
	if model.actions.baseline == nil {
		model.actions.baseline = make(map[string]pencodeActionBaseline)
	}
	if _, exists := model.actions.baseline[change.Action.ID]; !exists {
		var base pencodeActionBaseline
		if extension := model.actions.extensions[id]; extension != nil {
			for _, a := range extension.Actions {
				if a.ID == change.Action.ID {
					base.action = a
					break
				}
			}
		}
		for _, editor := range model.customEditors {
			if editor.ID == change.Action.ID {
				base.action, base.editor = editor.Action, editor
				break
			}
		}
		model.actions.baseline[change.Action.ID] = base
	}
	// A live description may change its location or associations.
	if change.Remove {
		model.removeEditors(change.Action.ID)
		model.actionRegistry().Remove(change.Action.ID)
	} else if change.Action.Location.IsEditor() {
		if !model.updateEditorAction(change.Action) {
			model.actionRegistry().Remove(change.Action.ID)
			if base := model.actions.baseline[change.Action.ID].editor; base != nil {
				editor := *base
				editor.Action = change.Action
				model.importEditors([]extensions.Editor{editor})
			} else if session != nil {
				model.importEditors([]extensions.Editor{session.Editor(change.Action)})
			}
		}
	} else {
		model.removeEditors(change.Action.ID)
		if err := model.actionRegistry().Update(change.Action); err != nil {
			model.registerExtensionAction(change.Action, id)
		}
	}
}

func (m *workspaceModel) switchActionContributions(previous *pencodeProjectActions) {
	for id, extension := range m.actions.extensions {
		if _, started := m.actions.sessions[id]; !started {
			m.startProjectActions(m.activeProjectState(), extension)
		}
	}
	for key := range previous.changes {
		if _, exists := m.actions.changes[key]; exists {
			continue
		}
		base := m.actions.baseline[key].action
		change := peb.ActionChange{Action: base}
		if base.ID == "" {
			change.Action.ID, change.Remove = key, true
		}
		owner := extensionOwner(key)
		m.applyActionChange(owner, m.actions.sessions[owner], change)
	}
	for key, change := range m.actions.changes {
		owner := extensionOwner(key)
		m.applyActionChange(owner, m.actions.sessions[owner], change)
	}
}

func (m *workspaceModel) disconnectProjectActions(p *pencodeProject, group *pencodeProjectActions, id string, session *extensions.ActionSession) {
	m.clearProjectExtensionUI(p, &group.ui, id)
	if group.changes == nil {
		group.changes = make(map[string]peb.ActionChange)
	}
	// A disconnected service loses its contributions only in its own project.
	if extension := m.actions.extensions[id]; extension != nil {
		for _, a := range extension.Actions {
			group.changes[a.ID] = peb.ActionChange{Action: a, Remove: true}
		}
	}
	for key, change := range group.changes {
		if extensionOwner(key) == id {
			change.Remove = true
			group.changes[key] = change
			if p == m.activeProjectState() {
				m.applyActionChange(id, session, change)
			}
		}
	}
	group.sessions[id] = nil
	delete(m.closing.lifecyclePending, session)
}
