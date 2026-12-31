package workbench

import (
	"path"
	"slices"

	htmlui "github.com/onix-engine/onix/ui/html"
)

func (state *pencodeExtensionUIState) setEditor(surface *pencodeExtensionSurface) {
	if current := state.editor; current != nil && current != surface && current.visible {
		current.saveScrollPositions()
	}
	state.editor = surface
}

func (model *workspaceModel) selectExtensionTab(surface *pencodeExtensionSurface) {
	if model.closing.action != pencodeCloseNone {
		return
	}
	model.cancelFileOpens()
	model.actions.ui.setEditor(surface)
	model.sourceState().Active = ""
	model.screen = pencodeWorkspace
}

func (model *workspaceModel) renderEditorTabs(view *htmlui.View, definitions *pencodeDefinitions) {
	source := model.sourceState()
	closeBlocked := source.tabCloseBlocked()
	tabs := model.collectEditorTabs()
	defer model.releaseEditorTabs(tabs)
	if n := len(tabs) - len(model.tabLayout); n > 0 {
		model.tabLayout = slices.Grow(model.tabLayout, n)
	} else {
		clear(model.tabLayout[len(tabs):])
	}
	model.tabLayout = model.tabLayout[:len(tabs)]
	groups := model.arrangeEditors(tabs, view)
	drag := &model.editorTabDrag
	preview := drag.active && drag.from < len(tabs) && drag.to < len(tabs) && tabs[drag.from].tab == drag.source
	setPanelVisible(view, "editor-tab-preview", preview)
	for i := range tabs {
		if preview {
			i = drag.previewIndex(i)
		}
		tab := tabs[i].tab
		props := tabProps{Model: model, Theme: model.workbenchTheme, Icons: model.fileIcons}
		var key uint64
		switch {
		case tab.source != nil:
			comparison := tab.source
			props.Source, props.Path = comparison, comparison.Path
			if comparison.graph != nil {
				props.Name, props.Icon = model.tr("代码图谱"), "icons/code-graph.svg"
				if comparison.Revision != "" || comparison.graph.scope.fromFiles || comparison.graph.scope.group != "" {
					props.Name = comparison.Path
				}
				props.Path = props.Name
			} else if comparison.branches != nil {
				props.Name, props.Icon = comparison.Path, "icons/git-branch.svg"
			} else {
				name := path.Base(comparison.Path)
				props.Name = name + " · " + comparison.Kind
				if comparison.Kind == "history" {
					props.Name += " · " + comparison.Revision[:8]
				} else if comparison.Kind == "local-history" {
					props.Name = name + " · " + model.tr("本地历史") + " · " + comparison.Revision
				}
				props.Icon = props.Icons.source(name, false)
				if props.Icon == "" {
					props.Icon = "icons/file-text.svg"
				}
			}
			props.Active, props.Preview = source.Active == comparison.Key, comparison.Preview
			props.Dirty, props.CloseDisabled = comparison.Result != comparison.Saved, closeBlocked
			key = componentKey(comparison.Key) ^ componentKey("sc-tab-group")
		case tab.surface != nil:
			surface := tab.surface
			props.Surface, props.Path, props.Name = surface, surface.rootID, surface.ui.Title
			props.Active, props.Busy, props.Unread = model.actions.ui.editor == surface, surface.ui.Busy, surface.ui.Unread
			for _, action := range model.actions.rows {
				if action.Ref == surface.invocation.anchor {
					props.Icon = action.Action.Icon
					break
				}
			}
			key = componentKey(surface.rootID)
		default:
			file := tab.file(model)
			props.Project, props.Path, props.Name = tab.project, file.Path, file.Name
			props.Active = tab.project == model.activeProjectState() && model.actions.ui.editor == nil && !source.visible() && model.activePath == tab.path
			props.Preview, props.Dirty = file.Preview, file.Dirty
			key = componentKey(file.Path)
			if project := tab.project; project != nil {
				props.Decoration = model.fileNameDecoration(project, file.treeEntry(project.Entries))
				key ^= componentKey(project.Path) * 1099511628211
			}
		}
		var pane *editorPane
		if groups != nil && groups.main.tab != tab {
			pane = groups.byID[tab.paneID()]
		}
		model.tabLayout[i].pane = pane
		model.tabLayout[i].bind(tab, &props)
		if preview && tab == drag.source {
			props.Placeholder = true
			view.Attr("root", "data-tab-drag", "")
			view.Attr("editor-tab-preview-icon", "src", props.iconSource("tab.activeForeground"))
			view.Text("editor-tab-preview-name", props.Name)
		}
		if pane == nil {
			view.AppendComponentChild("tabs", key, definitions.tab, props, struct{}{})
			if groups == nil || groups.main.tab != tab {
				continue
			}
			pane = &groups.main
		}
		group := editorPaneProps{Pane: pane, Style: pane.style, CodeStyle: model.editorStyle, Rail: pane.railStyle, Header: props, Main: pane == &groups.main, Active: props.Active}
		if !props.Active && tab.path != "" {
			file := tab.file(model)
			if doc := model.customDocumentFor(file); doc != nil {
				if doc.image != nil && doc.message == "" {
					group.Image = doc.image.source
				} else {
					group.Document, group.Definition, group.Message = doc, doc.definition, doc.message
				}
			} else if !file.text() {
				group.Message = model.tr("此文件是二进制文件、使用不支持的文本编码，或没有匹配的编辑器。是否使用代码编辑器打开？")
			}
		}
		view.AppendComponentChild("editor-panes", pane.key, definitions.pane, group, struct{}{})
	}
}

func (props *tabProps) iconSource(foreground string) string {
	icon := props.Icon
	if icon == "" {
		icon = props.Icons.source(props.Name, false)
	}
	if icon == "" {
		icon = "icons/file-text.svg"
	}
	return props.Model.themedIcon(icon, foreground)
}
