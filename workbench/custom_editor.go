package workbench

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/onix-engine/onix/html/parse"
	uinode "github.com/onix-engine/onix/scene/node"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/actions"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

const pencodeTextEditor = "text"

type pencodeCustomDocument struct {
	sourceTab     *sourceTab
	pairedGrid    *pencodeVirtualGrid
	draft         pencodeExtensionInput
	project       *pencodeProject
	provider      *extensions.Editor
	process       *extensions.EditorSession
	definition    *htmlui.Definition[*pencodeCustomDocument, struct{}]
	view          *peb.EditorView
	theme         *pencodeTheme
	model         *workspaceModel
	file          *openFile
	images        map[string][]byte
	links         map[string]string
	find          *pencodeRenderedFind
	selection     *pencodeExtensionSurface
	grid          *pencodeVirtualGrid
	lazy          *lazyDocumentImages
	image         *pencodeImageView
	content       string
	message       string
	bindings      []peb.EditorBinding
	scrollIDs     []string
	scrolls       []pencodeTabScrollOffset
	queue         [32]peb.EditorEvent
	head, count   int
	outerScroll   [2]float32
	inflight      bool
	savePending   bool
	restoreScroll bool
}

func editorMatch(editor *peb.Action, name string) int {
	score := 0
	for _, rule := range editor.Selectors {
		switch rule.Match {
		case peb.FileName:
			if name == rule.Pattern {
				return int(^uint(0) >> 1)
			}
		case peb.FileSuffix:
			if strings.HasSuffix(name, rule.Pattern) {
				score = max(score, len(rule.Pattern))
			}
		}
	}
	return score
}

// Text previews require a complete snapshot that fits in one PEB request.
func (f *openFile) customEditorName() string {
	if f == nil || f.page.Paged || f.snapshot().Len() > peb.MaxDocument {
		return ""
	}
	return f.Name
}

// File associations are resolved once per file/registry change. Exact names
// beat suffixes. Ties on specificity prefer Default, then the first sorted ID.
func (model *workspaceModel) fileEditor(file *openFile) *extensions.Editor {
	if file.customEditorName() == "" || file.editorID == pencodeTextEditor {
		return nil
	}
	if file.editorGeneration != 0 && file.editorGeneration == model.editorGeneration {
		return file.customEditor
	}
	file.editorGeneration, file.customEditor = model.editorGeneration, nil
	score := 0
	for _, editor := range model.customEditors {
		match := editorMatch(&editor.Action, file.Name)
		if editor.Location == peb.CompareWith || match == 0 || editor.Hidden || editor.Disabled {
			continue
		}
		if file.editorID == editor.ID {
			file.customEditor = editor
			return editor
		}
		if best := file.customEditor; best == nil || match > score || match == score && editor.Default && !best.Default {
			file.customEditor, score = editor, match
		}
	}
	if (file.customEditor == nil || file.editorID == pencodeImageEditor.ID) && imageFile(file.Name) {
		file.customEditor = &pencodeImageEditor
	}
	return file.customEditor
}

func (model *workspaceModel) activeCustomEditor() *extensions.Editor {
	return model.fileEditor(model.activeFile())
}
func (model *workspaceModel) textEditorActive() bool {
	file := model.activeFile()
	return !model.sourceState().visible() && file != nil && file.text() && (model.fileEditor(file) == nil || file.editorSplit && !model.drawer.narrow)
}

// Every resource can open a tab; unsupported types show an explicit text choice.
func (model *workspaceModel) canOpenFile(name string) bool { return name != "" }

func (model *workspaceModel) importEditors(editors []extensions.Editor) {
	for i := range editors {
		editor := &editors[i]
		model.customEditors = append(model.customEditors, editor)
		if err := model.actionRegistry().Register(actions.Definition{Action: editor.Action, Run: func(c peb.ActionContext) error {
			target := model
			if model.session != nil && model.session.active != nil {
				target = model.session.active.model
			}
			if !target.selectEditor(c.ID) {
				return fmt.Errorf("无法切换打开方式")
			}
			return nil
		}}); err != nil {
			model.extensionFeedback = err.Error()
		}
	}
	sort.Slice(model.customEditors, func(i, j int) bool { return model.customEditors[i].ID < model.customEditors[j].ID })
	model.editorGeneration++
	model.quickCount = -1
	model.refreshQuickMatches()
}

// Keep a document session when a live action only changes its description.
func (model *workspaceModel) updateEditorAction(action peb.Action) bool {
	for _, editor := range model.customEditors {
		if editor.ID != action.ID {
			continue
		}
		if err := model.actionRegistry().Update(action); err != nil {
			model.extensionFeedback = err.Error()
			return true
		}
		editor.Action = action
		model.editorGeneration++
		model.quickCount = -1
		model.refreshQuickMatches()
		return true
	}
	return false
}

func (model *workspaceModel) removeEditors(prefix string) {
	editors := model.customEditors[:0]
	for _, editor := range model.customEditors {
		if strings.HasPrefix(editor.ID, prefix) {
			model.actionRegistry().Remove(editor.ID)
		} else {
			editors = append(editors, editor)
		}
	}
	if len(editors) == len(model.customEditors) {
		return
	}
	clear(model.customEditors[len(editors):])
	model.customEditors = editors
	model.editorGeneration++
	model.quickCount = -1
	model.refreshQuickMatches()
}

func (d *pencodeCustomDocument) workspacePath() string {
	if d.project != nil {
		return d.project.Path
	}
	return d.model.projectPath
}

// Only native local opens produce absolute tab keys. Remote resources always
// go through the connection that owns the project.
func (d *pencodeCustomDocument) localDocumentDir() string {
	if filepath.IsAbs(d.file.Path) && !d.model.session.windowProfile().Remote() {
		return filepath.Dir(d.file.Path)
	}
	return ""
}

func (d *pencodeCustomDocument) scopedEditor() extensions.Editor {
	editor := *d.provider
	editor.LocalDocumentDir = d.localDocumentDir()
	return editor
}

func (model *workspaceModel) customDocument() *pencodeCustomDocument {
	return model.customDocumentFor(model.activeFile())
}

func (model *workspaceModel) customDocumentFor(file *openFile) *pencodeCustomDocument {
	if !model.backendConnected() {
		return nil
	}
	provider := model.fileEditor(file)
	if provider == nil {
		return nil
	}
	if document := model.customDocuments[file]; document != nil {
		if document.provider == provider {
			return document
		}
		document.close()
	}
	return model.startCustomDocument(file, provider, nil)
}

func (model *workspaceModel) startCustomDocument(file *openFile, provider *extensions.Editor, tab *sourceTab) *pencodeCustomDocument {
	if model.customDocuments == nil {
		model.customDocuments = make(map[*openFile]*pencodeCustomDocument)
	}
	document := &pencodeCustomDocument{sourceTab: tab, file: file, project: model.activeProjectState(), provider: provider, model: model, content: file.content(), message: model.tr("正在加载编辑工具…")}
	model.customDocuments[file] = document
	if provider == &pencodeImageEditor {
		document.loadImage()
		return document
	}
	scoped := document.scopedEditor()
	scoped.Output = model.projectOutput(document.project).Channel("Editor: " + provider.Text)
	document.process = scoped.Start(document.workspacePath(), model.extensionSettingValues(extensionOwner(provider.ID)), model.backgroundWake())
	event := peb.EditorEvent{Kind: "open"}
	if tab != nil {
		event.Kind, event.Value = "compare", tab.comparison.input
	}
	document.enqueue(event)
	document.dispatch()
	return document
}

func (document *pencodeCustomDocument) enqueue(event peb.EditorEvent) {
	if document.sourceTab == nil && event.Kind != "open" && event.Kind != "documentchange" && document.project != nil {
		pinProjectFile(document.project, document.file.Path)
	}
	if document.count == len(document.queue) {
		document.fail(fmt.Errorf("编辑工具事件队列已满，请重新打开文件"))
		return
	}
	index := (document.head + document.count) % len(document.queue)
	document.queue[index] = event
	document.count++
}

func (document *pencodeCustomDocument) dispatch() {
	if document.inflight || document.process == nil {
		return
	}
	if document.count == 0 {
		if document.content == document.file.content() {
			return
		}
		document.enqueue(peb.EditorEvent{Kind: "documentchange"})
	}
	message := peb.EditorMessage{Editor: document.provider.LocalID, Path: editorFilePath(document.workspacePath(), document.file.Path), Content: document.file.content(), Binary: !document.file.text(), Event: document.queue[document.head]}
	if message.Binary {
		message.Content = ""
	}
	if !document.process.Submit(message) {
		document.fail(fmt.Errorf("编辑工具已停止"))
		return
	}
	document.content = document.file.content()
	document.inflight = true
	document.queue[document.head] = peb.EditorEvent{}
	document.head = (document.head + 1) % len(document.queue)
	document.count--
}

func (document *pencodeCustomDocument) fail(err error) {
	document.replaceLazyImages(nil)
	document.message = "编辑工具失败：" + err.Error()
	document.model.setActiveStatus(document.message)
	document.process.Close()
	document.process, document.inflight, document.count = nil, false, 0
	clear(document.queue[:])
	if document.model.fontResources != nil {
		markPencodeRootDirtyByModel(document.model.fontResources, document.model)
	}
}

func (document *pencodeCustomDocument) busy() bool {
	if document.provider == &pencodeImageEditor {
		return false
	}
	return document.inflight || document.count != 0 || document.process != nil && document.content != document.file.content()
}

func (model *workspaceModel) pollCustomEditors() bool {
	changed := false
	for file, document := range model.customDocuments {
		files := model.files
		if document.project != nil {
			files = document.project.Files
		}
		if document.sourceTab != nil {
			if model.comparisonProvider(file.Name) != document.provider {
				document.sourceTab.comparison.close()
				changed = true
				continue
			}
		} else if files[file.Path] != file || model.fileEditor(file) != document.provider {
			document.close()
			delete(model.customDocuments, file)
			changed = true
			continue
		}
		if document.provider == &pencodeImageEditor {
			if !document.inflight && document.content != file.content() {
				document.loadImage()
				changed = true
			}
			continue
		}
		if document.process == nil {
			continue
		}
		if document.lazy != nil && document.lazy.running != 0 {
			document.pollLazyImages()
		}
		select {
		case result, ok := <-document.process.Results:
			changed = true
			document.inflight = false
			if !ok {
				document.fail(fmt.Errorf("%s", model.tr("扩展进程已退出")))
				continue
			}
			if result.Err != nil {
				document.fail(result.Err)
				continue
			}
			// Undo/reload may have replaced the snapshot during this exchange.
			// Discard stale changes and send the current host document next.
			if !result.Message.Binary && result.Message.Content != file.content() {
				document.dispatch()
				continue
			}
			if result.Reply.Content != nil {
				if !file.text() {
					document.fail(fmt.Errorf("%s", model.tr("当前仅支持文本文件内容修改")))
					continue
				}
				model.applyFileContent(file, document.project, *result.Reply.Content, true)
				document.content = file.content()
			}
			if result.Reply.View != nil {
				if err := document.setView(result.Reply.View); err != nil {
					document.fail(err)
					continue
				}
				document.images = model.replaceExtensionImages(document.images, result.Assets)
			} else if document.definition == nil {
				document.fail(fmt.Errorf("%s", model.tr("扩展没有提供 HTML 视图")))
				continue
			}
			document.message = ""
		default:
		}
		document.dispatch()
		if document.savePending && !document.busy() {
			document.savePending = false
			if _, err := model.requestFileSave(document.project, file); err != nil {
				model.setProjectStatus(document.project, err.Error())
			}
			changed = true
		}
	}
	if model.customClose.action != pencodeCloseNone {
		request := model.customClose
		model.customClose = pencodeCloseRequest{}
		switch {
		case request.editorTabs != nil:
			model.beginEditorClose(request)
		case request.action == pencodeCloseTab:
			if request.project != nil {
				model.closeProjectTab(request.project, request.path)
			} else {
				model.closeTab(request.path)
			}
		case request.action == pencodeCloseProject:
			model.closeProject(request.project)
		case request.action >= pencodeCloseOtherTabs && request.action <= pencodeCloseAllTabs:
			model.closeProjectTabs(request.action, request.project, request.path)
		case request.action == pencodeCloseWindow:
			if model.requestWindowClose() && model.app != nil {
				model.app.RequestClose()
			}
		}
		changed = changed || model.customClose.action == pencodeCloseNone
	}
	return changed
}

func (document *pencodeCustomDocument) setView(view *peb.EditorView) error {
	if isPencodeGridChunk(view) {
		return document.acceptGridChunk(view)
	}
	previousGrid := document.grid
	preserveGridSelection := document.view != nil && document.view.HTML == view.HTML
	var theme *pencodeTheme
	if document.model != nil {
		theme = document.model.workbenchTheme
	}
	if previous := document.view; document.image == nil && previous != nil && document.theme == theme && previous.HTML == view.HTML && previous.CSS == view.CSS && slices.Equal(previous.Events, view.Events) {
		document.view, document.bindings = view, view.Events
		return nil
	}
	var links map[string]string
	var lazy *lazyDocumentImages
	var searchable *uinode.Node
	var grid, paired *pencodeVirtualGrid
	var gridErr error
	var selectables []pencodeExtensionSelectable
	var focus []pencodeExtensionFocus
	var scrollIDs []string
	var tree *uinode.Node
	if document.image != nil {
		tree = document.imageTree()
	} else {
		var err error
		tree, err = parse.ParseTree(view.HTML)
		if err != nil {
			return err
		}
	}
	prefix := fmt.Sprintf("pencode-extension-editor/%p/", document)
	scrollPrefix := prefix + "scroll/"
	controlPrefix := prefix + "control-"
	textView := strings.Contains(view.HTML, "data-pencode-searchable") || strings.Contains(view.HTML, "data-pencode-selectable") || strings.Contains(view.HTML, "data-pencode-grid")
	index := 0
	if err := validateExtensionTree(view, tree, nil, func(node *uinode.Node, hidden bool) {
		if node.Data == "img" && node.AttrValue("loading") == "lazy" {
			document.bindLazyImage(&lazy, node)
		}
		prepareExtensionViewNode(node, prefix, &index, textView)
		if !hidden {
			if id := tabScrollNodeID(node, scrollPrefix, controlPrefix, len(scrollIDs)); id != "" {
				scrollIDs = append(scrollIDs, id)
			}
		}
		if source, ok := node.Attr("data-pencode-grid"); ok && !hidden && gridErr == nil {
			if grid != nil {
				if document.sourceTab != nil && paired == nil {
					paired, gridErr = parsePencodeGrid(node, source)
				} else {
					gridErr = fmt.Errorf("unexpected additional virtual grid")
				}
			} else {
				grid, gridErr = parsePencodeGrid(node, source)
			}
		}
		if !hidden {
			ref, _ := node.Attr("data-ref")
			id, _ := node.Attr("id")
			if _, ok := node.Attr("data-pencode-selectable"); ok && ref != "" {
				selectables = append(selectables, pencodeExtensionSelectable{ref: ref, id: id})
			}
			switch node.Data {
			case "button", "input", "textarea", "select", "a":
				role, _ := node.Attr("role")
				focus = append(focus, pencodeExtensionFocus{ref: ref, id: id, selectText: node.Data == "a" || role == "link"})
			}
		}
		if _, ok := node.Attr("data-pencode-searchable"); ok && !hidden && searchable == nil {
			if ref, _ := node.Attr("data-ref"); ref != "" {
				searchable = node
			}
		}
		if node.Data != "a" || hidden {
			return
		}
		ref, _ := node.Attr("data-ref")
		href, _ := node.Attr("href")
		if ref != "" && href != "" {
			if extensionOwnsClick(view.Events, ref) {
				return
			}
			if links == nil {
				links = make(map[string]string)
			}
			links[ref] = href
		}
	}); err != nil {
		return err
	}
	if gridErr != nil {
		return gridErr
	}
	// A replacement using the same source may race a queued chunk. Keep
	// request IDs monotonic even when a theme or navigation resets the grid.
	for _, pair := range [2][2]*pencodeVirtualGrid{{previousGrid, grid}, {document.pairedGrid, paired}} {
		old, next := pair[0], pair[1]
		if old == nil || next == nil || old.remote == nil || next.remote == nil || old.remote.name != next.remote.name {
			continue
		}
		next.remote.sequence = old.remote.sequence
		if document.sourceTab != nil && document.theme != theme || document.sourceTab == nil && !preserveGridSelection {
			continue
		}
		node, reveal := next.node, next.revealCell
		*next = *old
		next.node, next.revealCell, next.component = node, reveal, 0
		node.SetAttr("style", old.node.AttrValue("style"))
		for _, metadata := range next.metadata {
			metadata.Parent = node
		}
	}
	componentTemplate, err := htmlui.NewDocumentTemplate(tree)
	if err != nil {
		return err
	}
	definition, err := htmlui.DefineScoped(componentTemplate, theme.resolveCSS(view.CSS), htmlui.Behavior[*pencodeCustomDocument, struct{}]{
		Render: func(context htmlui.RenderContext[*pencodeCustomDocument, struct{}], target *htmlui.View) {
			doc := *context.Props
			if doc.image != nil {
				doc.image.render(target)
			}
			if doc.lazy != nil && doc.lazy.render(target, context.Component, doc.grid == nil && doc.image == nil) {
				return
			}
			if doc.pairedGrid != nil {
				doc.pairedGrid.component = context.Component
				doc.pairedGrid.renderExtent(target)
				doc.pairedGrid.render(target, doc.theme)
			}
			if doc.grid != nil {
				doc.grid.component = context.Component
				doc.grid.renderExtent(target)
				doc.grid.render(target, doc.theme)
				if doc.find != nil {
					doc.find.chunks, doc.find.dirty = doc.grid.chunks, true
				}
			}
			for _, event := range (*context.Props).bindings {
				target.Event(event.Ref, htmlui.EventKind(event.Kind))
			}
			for ref := range (*context.Props).links {
				target.Event(ref, htmlui.EventClick)
			}
		},
		HandleEvent: func(context *htmlui.ComponentEventContext[*pencodeCustomDocument, struct{}]) {
			doc := *context.Props
			if doc.model.closing.action != pencodeCloseNone {
				return
			}
			if doc.image != nil && context.Event.Kind == htmlui.EventClick {
				doc.image.action(context.Ref)
				return
			}
			if doc.process == nil {
				return
			}
			event := context.Event
			if href := doc.links[context.Ref]; event.Kind == htmlui.EventClick && href != "" {
				doc.openLink(href)
				return
			}
			doc.enqueue(peb.EditorEvent{Kind: string(event.Kind), Ref: context.Ref, Value: event.Value, InputType: event.InputType, Data: event.Data, Checked: event.Checked, Selected: uint32(max(0, event.Selected)), Anchor: uint32(max(0, event.Anchor)), Focus: uint32(max(0, event.Focus))})
			doc.dispatch()
		},
	})
	if err != nil {
		return err
	}
	if m := document.model; document.definition != nil && m != nil && m.activeFile() == document.file {
		document.draft.captureFocused(m.fontResources, focus, "")
	}
	if len(selectables) > 0 {
		if document.selection == nil {
			document.selection = &pencodeExtensionSurface{model: document.model, document: document}
		}
		if document.view != nil && document.view.HTML != view.HTML && document.model.actions.ui.selection.surface == document.selection {
			document.model.actions.ui.selection.surface, document.model.actions.ui.selection.grid = nil, nil
		}
		document.selection.tree, document.selection.view = tree, view
		document.selection.selectables, document.selection.focus = selectables, focus
	} else {
		document.selection = nil
	}
	document.replaceLazyImages(lazy)
	document.definition, document.bindings, document.links = definition, view.Events, links
	document.scrollIDs = scrollIDs
	document.view, document.theme, document.grid, document.pairedGrid = view, theme, grid, paired
	if preserveGridSelection && previousGrid != nil && grid != nil && document.model != nil {
		grid.highlight = previousGrid.highlight
		grid.pinnedRow, grid.pinnedTop, grid.pinnedHeight = previousGrid.pinnedRow, previousGrid.pinnedTop, 0
		selection := &document.model.actions.ui.selection
		if selection.surface == document.selection && selection.grid == previousGrid {
			selection.grid = grid
		}
	}
	if searchable != nil {
		if document.find == nil {
			document.find = &pencodeRenderedFind{}
		}
		if grid != nil {
			document.find.tree, document.find.grid = searchable, grid
			document.find.content = snapshotText(grid.content)
			document.find.chunks = nil
			document.find.dirty, document.find.reveal = true, true
		} else {
			document.find.setTree(searchable)
		}
	} else {
		document.find = nil
	}
	return nil
}

func (document *pencodeCustomDocument) syncTheme() error {
	if document.view == nil || document.theme == document.model.workbenchTheme {
		return nil
	}
	if !strings.Contains(document.view.CSS, "var(--vscode-") {
		document.theme = document.model.workbenchTheme
		return nil
	}
	return document.setView(document.view)
}

func (document *pencodeCustomDocument) openLink(href string) {
	u, err := url.Parse(href)
	if err != nil {
		return
	}
	if u.Scheme == "" && u.Host != "" {
		u.Scheme = "https"
	}
	switch u.Scheme {
	case "http", "https", "mailto":
		output := document.model.projectOutput(document.project).Channel("Editor: " + document.provider.Text)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := openExternalCommand(ctx, u.String()).Run(); err != nil && output != nil {
				fmt.Fprintf(output, "[ERROR] 无法打开链接：%v\n", err)
			}
		}()
	case "":
		if u.Path == "" {
			return
		}
		file := document.file.Path
		localDir := document.localDocumentDir()
		if localDir != "" {
			file = filepath.Base(file)
		}
		name := path.Join(path.Dir(file), u.Path)
		if strings.HasPrefix(u.Path, "/") {
			name = strings.TrimPrefix(path.Clean(u.Path), "/")
		}
		if name == ".." || strings.HasPrefix(name, "../") {
			return
		}
		if localDir != "" {
			name = externalTabPath(document.workspacePath(), filepath.Join(localDir, filepath.FromSlash(name)))
		}
		if document.project != nil {
			document.model.openProjectFile(document.project, name)
		} else {
			document.model.openFile(name)
		}
	}
}

func (model *workspaceModel) renderCustomEditor(view *htmlui.View) *pencodeCustomDocument {
	model.renderTextEditorPageState(view)
	view.RemoveAttr("editor-body", "data-editor-split")
	view.Attr("editor-split", "hidden", "")
	view.Attr("editor-open-text", "hidden", "")
	view.Attr("editor-image", "hidden", "")
	view.RemoveAttr("custom-editor", "data-comparison")
	if tab := model.sourceState().activeTab(); tab != nil && model.sourceState().visible() && tab.comparison != nil {
		if provider := model.comparisonProvider(tab.Path); provider != nil && model.backendConnected() {
			c := tab.comparison
			if c.document == nil {
				file := &openFile{Path: editorFilePath(c.root, tab.Path), Name: filepath.Base(tab.Path), unsupported: true}
				c.document = model.startCustomDocument(file, provider, tab)
			}
			view.Attr("custom-editor", "data-comparison", "")
			view.Attr("editor-tools", "hidden", "")
			view.RemoveAttr("custom-editor", "hidden")
			model.mountCustomDocument(view, c.document, "")
			return c.document
		}
	}
	if model.sourceState().visible() {
		view.Attr("custom-editor", "hidden", "")
		view.Attr("editor-tools", "hidden", "")
		return nil
	}
	file := model.activeFile()
	model.renderEditorHeader(view, file)
	if file == nil {
		view.Attr("editor-tools", "hidden", "")
		view.Attr("custom-editor", "hidden", "")
		return nil
	}
	model.syncActions()
	image := imageFile(file.Name) && !file.page.Paged
	available := model.actions.openWithCount > 0 || image
	if image {
		view.RemoveAttr("editor-image", "hidden")
		view.Event("editor-image", htmlui.EventClick)
		view.Attr("editor-image", "aria-pressed", strconv.FormatBool(model.fileEditor(file) == &pencodeImageEditor))
		view.Attr("editor-image-icon", "src", model.themedIcon("icons/image.svg", "icon.foreground"))
	}
	view.Event("editor-split", htmlui.EventClick)
	view.Event("editor-text", htmlui.EventClick)
	view.Attr("editor-split-icon", "src", model.themedIcon("icons/split-horizontal.svg", "icon.foreground"))
	view.Attr("editor-text-icon", "src", model.themedIcon("icons/code.svg", "icon.foreground"))
	selected := model.fileEditor(file)
	view.Attr("editor-text", "aria-pressed", strconv.FormatBool(selected == nil))
	split := !model.drawer.narrow && file.editorSplit && selected != nil && file.text()
	view.Attr("editor-split", "aria-pressed", strconv.FormatBool(split))
	if split {
		view.Attr("editor-body", "data-editor-split", "")
	} else {
		view.RemoveAttr("editor-body", "data-editor-split")
	}
	if available {
		view.RemoveAttr("editor-tools", "hidden")
	} else {
		view.Attr("editor-tools", "hidden", "")
	}
	if available {
		view.RemoveAttr("editor-text", "hidden")
		if file.text() && !model.drawer.narrow {
			view.RemoveAttr("editor-split", "hidden")
		}
	} else {
		view.Attr("editor-text", "hidden", "")
		view.Attr("editor-split", "hidden", "")
	}
	document := model.customDocument()
	if document == nil && model.textEditorActive() {
		view.Attr("custom-editor", "hidden", "")
		return nil
	}
	view.RemoveAttr("custom-editor", "hidden")
	message := model.tr("此文件是二进制文件、使用不支持的文本编码，或没有匹配的编辑器。是否使用代码编辑器打开？")
	if document == nil {
		view.RemoveAttr("editor-open-text", "hidden")
		view.Event("editor-open-text", htmlui.EventClick)
	}
	model.mountCustomDocument(view, document, message)
	return document
}

func (model *workspaceModel) mountCustomDocument(view *htmlui.View, document *pencodeCustomDocument, message string) {
	if document != nil {
		if err := document.syncTheme(); err != nil {
			document.fail(err)
		}
		message = document.message
		if document.definition != nil {
			view.AppendComponentChild("custom-editor-content", 1, document.definition, document, struct{}{})
		}
	}
	view.Text("custom-editor-status", message)
	if message == "" {
		view.Attr("custom-editor-status", "hidden", "")
	} else {
		view.RemoveAttr("custom-editor-status", "hidden")
	}
}

func (model *workspaceModel) selectEditor(id string) bool {
	file := model.activeFile()
	if file == nil {
		return false
	}
	if document := model.customDocuments[file]; document != nil && document.busy() {
		model.setActiveStatus(model.tr("请等待编辑工具完成操作"))
		return false
	}
	if id == pencodeTextEditor {
		if !file.text() {
			if err := model.requestTextEditor(file); err != nil {
				model.setActiveStatus(err.Error())
				return false
			}
			return true
		}
		file.editorID, file.editorSplit = id, false
	} else if id == pencodeImageEditor.ID {
		if !imageFile(file.Name) || file.page.Paged {
			return false
		}
		file.editorID = id
	} else {
		found := false
		for _, editor := range model.customEditors {
			if editor.Location != peb.CompareWith && editor.ID == id && !editor.Hidden && !editor.Disabled && editorMatch(&editor.Action, file.customEditorName()) != 0 {
				found = true
				break
			}
		}
		if !found {
			return false
		}
		file.editorID = id
	}
	if id != pencodeTextEditor && model.fileIO != nil {
		for _, job := range model.fileIO.pending {
			if job.kind == fileReopenText && job.file == file {
				job.cancel()
			}
		}
	}
	file.editorGeneration = 0
	model.findOpen, model.replaceOpen = false, false
	model.clearFindCache()
	model.resetHighlight()
	return true
}

// Splitting keeps the native source on the left and the selected view on the right.
func (model *workspaceModel) toggleEditorSplit() bool {
	file := model.activeFile()
	if file == nil || !file.text() || model.sourceState().visible() {
		return false
	}
	if file.editorSplit {
		file.editorSplit = false
		model.resetHighlight()
		return true
	}
	if model.fileEditor(file) == nil {
		for _, editor := range model.customEditors {
			if editor.Location != peb.CompareWith && !editor.Hidden && !editor.Disabled && editorMatch(&editor.Action, file.Name) != 0 {
				if !model.selectEditor(editor.ID) {
					return false
				}
				break
			}
		}
		if model.fileEditor(file) == nil && imageFile(file.Name) {
			model.selectEditor(pencodeImageEditor.ID)
		}
	}
	if model.fileEditor(file) == nil {
		return false
	}
	file.editorSplit = true
	model.resetHighlight()
	return true
}

func (document *pencodeCustomDocument) close() {
	if document.sourceTab != nil {
		document.sourceTab.comparison.document = nil
	}
	if document.provider == &pencodeImageEditor && document.model.fileIO != nil {
		for _, job := range document.model.fileIO.pending {
			if job.imageDocument == document {
				job.cancel()
			}
		}
	}
	if document.model.findPreview == document {
		document.model.findPreview = nil
	}
	document.process.Close()
	document.replaceLazyImages(nil)
	document.images = document.model.replaceExtensionImages(document.images, nil)
	document.definition, document.view, document.links = nil, nil, nil
	document.bindings, document.content = nil, ""
	document.find, document.selection, document.grid = nil, nil, nil
	clear(document.queue[:])
}

func (model *workspaceModel) closeCustomEditors() {
	for file, document := range model.customDocuments {
		document.close()
		delete(model.customDocuments, file)
	}
}

// Validate retained region trees in their original parent context, including
// inherited visibility and uniqueness across both template and region nodes.
func validateExtensionTree(view *peb.EditorView, root *uinode.Node, regions map[string]*uinode.Node, visit func(*uinode.Node, bool)) error {
	scratch := pencodeExtensionScratches.Get().(*pencodeExtensionScratch)
	defer scratch.release()
	return scratch.validate(view, root, regions, visit)
}

func (s *pencodeExtensionScratch) validate(view *peb.EditorView, root *uinode.Node, regions map[string]*uinode.Node, visit func(*uinode.Node, bool)) error {
	refs, ids := s.refs, s.ids
	var validate func(*uinode.Node, bool) error
	validate = func(node *uinode.Node, hidden bool) error {
		_, nodeHidden := node.Attr("hidden")
		hidden = hidden || nodeHidden
		// Validate generated identifiers too when the visitor annotates nodes.
		if visit != nil {
			visit(node, hidden)
		}
		if id, _ := node.Attr("id"); id != "" && !strings.HasPrefix(id, "pencode-extension-") {
			return fmt.Errorf("扩展元素 id 必须以 pencode-extension- 开头：%s", id)
		}
		if id, _ := node.Attr("id"); id != "" {
			if ids[id] {
				return fmt.Errorf("重复的 id：%s", id)
			}
			ids[id] = true
		}
		if ref, _ := node.Attr("data-ref"); ref != "" {
			if refs[ref] {
				return fmt.Errorf("重复的 data-ref：%s", ref)
			}
			refs[ref] = true
		}
		children := node.Children
		if ref, _ := node.Attr("data-ref"); regions[ref] != nil {
			children = regions[ref].Children
		}
		for _, child := range children {
			if err := validate(child, hidden); err != nil {
				return err
			}
		}
		return nil
	}
	if err := validate(root, false); err != nil {
		return err
	}
	for _, event := range view.Events {
		if !refs[event.Ref] {
			return fmt.Errorf("事件缺少对应的 data-ref：%s", event.Ref)
		}
		switch htmlui.EventKind(event.Kind) {
		case htmlui.EventClick, htmlui.EventInput, htmlui.EventChange, htmlui.EventFocus, htmlui.EventBlur, htmlui.EventSubmit, htmlui.EventReset:
		default:
			return fmt.Errorf("不支持的扩展视图事件 %q", event.Kind)
		}
	}
	return nil
}
