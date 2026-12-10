package workbench

import (
	"math"
	"strings"
	"testing"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

func TestExtensionTabPreservesNestedScroll(t *testing.T) {
	app, m, _, input := languageInteractionFixture(t)
	w := m.fontResources
	process := &extensions.ActionSession{}
	view := &peb.EditorView{
		HTML: `<main data-pencode-layout="fill"><section data-ref="preview"><div></div></section></main>`,
		CSS:  `section { width: 300px; height: 200px; overflow: auto } section > div { width: 900px; height: 800px }`,
	}
	if err := m.applyExtensionUI("test", process, peb.UI{ID: "preview", Title: "Preview", Kind: peb.EditorTab, View: view}); err != nil {
		t.Fatal(err)
	}
	tab := m.actions.ui.editor
	project := m.activeProjectState()
	markPencodeRootDirtyByModel(w, m)
	languageInteractionStep(t, app)
	area := func() *scene.UIScroll {
		t.Helper()
		scroll := w.Mut[scene.UIScroll](tabScrollArea(w, m.surface, tab.prefix+"control-preview"))
		if scroll == nil {
			t.Fatal("missing preview scroll area")
		}
		return scroll
	}
	want := [2]float32{-115, -270}
	area().Position = want
	editorContextClick(t, app, m, input, fileTabID(project, project.ActivePath))
	if m.actions.ui.editor != nil {
		t.Fatal("file tab did not become active")
	}
	editorContextClick(t, app, m, input, fileTabID(nil, tab.rootID))
	if got := area().Position; m.actions.ui.editor != tab || got != want {
		t.Fatalf("scroll after returning to extension tab = %v, want %v", got, want)
	}
}

func TestCodexTabTitleEllipsis(t *testing.T) {
	app, session := newPencodeTestApp(t)
	m := session.active.model
	process := &extensions.ActionSession{}
	const short = "Review"
	for _, title := range []string{strings.Repeat("会话宽度firstHeroCureTime", 6), short} {
		if err := m.applyExtensionUI("codex", process, peb.UI{ID: "composer", Title: title, Kind: peb.EditorTab, View: &peb.EditorView{HTML: "<p>Codex</p>"}}); err != nil {
			t.Fatal(err)
		}
		markPencodeRootDirtyByModel(m.fontResources, m)
		languageInteractionStep(t, app)
		tab := editorContextBounds(t, m, "active-tab")
		closeButton := editorContextBounds(t, m, "file-tab-close:"+m.actions.ui.editor.rootID)
		if tab.Width > 240 || closeButton.X+closeButton.Width > tab.X+tab.Width {
			t.Fatalf("unexpected tab or close button bounds: tab=%+v close=%+v", tab, closeButton)
		}
		if title == short && tab.Width >= 240 {
			t.Fatal("short title expanded to the tab width limit")
		}
		matched := false
		for _, text := range m.fontResources.Query[scene.Text2D]() {
			label := text.Ref().Text().String()
			if title == short {
				matched = label == title
			} else {
				prefix, ellipsis := strings.CutSuffix(label, "…")
				matched = ellipsis && prefix != "" && strings.Contains(title, prefix)
			}
			if matched {
				break
			}
		}
		if !matched {
			t.Fatalf("unexpected rendered label for %q", title)
		}
	}
}

func TestExtensionEditorTabBusyAnimationFollowsBackgroundUpdates(t *testing.T) {
	app, session := newPencodeTestApp(t)
	m := session.active.model
	m.app.GetViewport = func() (int, int) { return 1440, 900 }
	app.World.InsertResource(scene.ViewportSize{Width: 1440, Height: 900, ScaleFactor: 1})
	for _, camera := range app.World.Query[scene.Camera]().All {
		camera.Mut().UpdateViewport(1440, 900)
	}
	process := &extensions.ActionSession{}
	results := make(chan extensions.ActionResult, 1)
	process.Results = results
	m.actions.sessions = map[string]*extensions.ActionSession{"codex-test": process}
	t.Cleanup(func() { delete(m.actions.sessions, "codex-test") })
	show := func(busy, unread bool) {
		t.Helper()
		results <- extensions.ActionResult{UI: &peb.UI{
			ID: "task", Title: "Task", Kind: peb.EditorTab, Busy: busy, Unread: unread,
			View: &peb.EditorView{HTML: `<p>reply</p>`},
		}}
		for range 3 {
			languageInteractionStep(t, app)
		}
	}
	show(true, false)
	surface := m.actions.ui.editor
	state, _ := app.World.GetResource[*input.State]()
	closeID := "file-tab-close:" + surface.rootID
	hoverClose := func() {
		t.Helper()
		control, ok := htmlui.ControlByID(app.World, m.surface, closeID)
		if !ok {
			t.Fatal("busy tab close control is missing")
		}
		bounds := editorContextBounds(t, m, closeID)
		scale := float64(m.settings.Zoom) / 100
		state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(bounds.X+bounds.Width/2) * scale, Y: float64(bounds.Y+bounds.Height/2) * scale})
		languageInteractionStep(t, app)
		if inputState, ok := app.World.Get[scene.InputState2D](control); !ok || !inputState.Hovered {
			t.Fatal("mouse did not enter the busy tab close control")
		}
	}
	hoverClose()
	if m.actions.ui.editor != surface || !htmlui.Animating(app.World) {
		t.Fatal("hovering the active busy tab changed selection or stopped its animation")
	}
	state.Enqueue(input.Event{Kind: input.EventMouseMove, X: 0, Y: 0})
	languageInteractionStep(t, app)
	show(false, false)
	file, project := m.activeProjectState().ActivePath, m.activeProjectState()
	m.selectProjectTab(project, file)
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	check := func(busy, unread bool) {
		t.Helper()
		if m.actions.ui.editor != nil || surface.ui.Busy != busy || surface.ui.Unread != unread {
			t.Fatal("background busy update changed selection or lost state")
		}
		found := false
		for _, access := range m.fontResources.Query[htmlui.Component[tabProps, struct{}]]() {
			props := access.Ref().Props
			if props.Surface == surface {
				found = true
				if props.Busy != busy || props.Unread != unread || props.Active {
					t.Fatal("busy update did not reach the inactive tab", props)
				}
			}
		}
		if !found || htmlui.Animating(app.World) != busy {
			t.Fatalf("tab animation scheduling: found=%t animating=%t busy=%t", found, htmlui.Animating(app.World), busy)
		}
	}
	check(false, false)
	show(true, false)
	check(true, false)
	root, _ := m.fontResources.Get[htmlui.Component[appProps, appState]](m.root)
	show(true, false)
	check(true, false)
	current, _ := m.fontResources.Get[htmlui.Component[appProps, appState]](m.root)
	if root.State.Revision != current.State.Revision {
		t.Fatal("unchanged busy streaming update rebuilt the workbench")
	}
	show(false, false)
	check(false, false)
	show(false, true)
	check(false, true)
	show(true, false)
	check(true, false)
	hoverClose()
	check(true, false)
	show(false, true)
	check(false, true)
	show(true, false)
	check(true, false)
	editorContextClick(t, app, m, state, closeID)
	for range 3 {
		languageInteractionStep(t, app)
	}
	if len(m.actions.ui.surfaces) != 0 || htmlui.Animating(app.World) {
		t.Fatalf("clicking the busy icon did not close the tab and stop its animation: surfaces=%d animating=%t", len(m.actions.ui.surfaces), htmlui.Animating(app.World))
	}
}

func TestExtensionEditorTabFollowsOutputUntilUserScrolls(t *testing.T) {
	app, session := newPencodeTestApp(t)
	m := session.active.model
	w := m.fontResources
	m.app.GetViewport = func() (int, int) { return 1440, 900 }
	app.World.InsertResource(scene.ViewportSize{Width: 1440, Height: 900, ScaleFactor: 1})
	show := func(lines int) {
		t.Helper()
		if err := m.applyExtensionUI("codex-test", &extensions.ActionSession{}, peb.UI{ID: "stream", Title: "Stream", Kind: peb.EditorTab, View: &peb.EditorView{HTML: strings.Repeat(`<p>streamed output</p>`, lines)}}); err != nil {
			t.Fatal(err)
		}
		markPencodeRootDirtyByModel(w, m)
		languageInteractionStep(t, app)
	}
	scroll := func() *scene.UIScroll {
		t.Helper()
		node, ok := w.HTMLNode(m.surface, m.actions.ui.editor.contentID)
		if !ok {
			t.Fatal("content missing")
		}
		area, ok := node.ScrollContainer()
		if !ok {
			t.Fatal("content has no scroll container")
		}
		s := w.Mut[scene.UIScroll](area)
		if s == nil {
			t.Fatal("content scroll missing")
		}
		return s
	}
	show(100)
	s := scroll()
	if end := s.ContentSize.Y() - s.ViewportSize.Y(); end < 100 || math.Abs(float64(s.Position.Y()+end)) > 1 {
		t.Fatalf("new conversation did not show latest output: %+v", s)
	}
	s.Position[1] = 0
	show(120)
	if scroll().Position.Y() != 0 {
		t.Fatal("streaming displaced a user reading old messages")
	}
	s = scroll()
	s.Position[1] = -(s.ContentSize.Y() - s.ViewportSize.Y())
	show(140)
	s = scroll()
	if end := s.ContentSize.Y() - s.ViewportSize.Y(); math.Abs(float64(s.Position.Y()+end)) > 1 {
		t.Fatal("streaming did not follow the bottom")
	}
	first := m.actions.ui.editor
	project := m.activeProjectState()
	m.selectProjectTab(project, project.ActivePath)
	markPencodeRootDirtyByModel(w, m)
	languageInteractionStep(t, app)
	if m.actions.ui.editor != nil {
		t.Fatal("project editor tab did not become active")
	}
	m.selectExtensionTab(first)
	markPencodeRootDirtyByModel(w, m)
	languageInteractionStep(t, app)
	s = scroll()
	if end := s.ContentSize.Y() - s.ViewportSize.Y(); math.Abs(float64(s.Position.Y()+end)) > 1 {
		t.Fatalf("switching editor tabs lost the bottom position: %+v", s)
	}
}

func TestExtensionEditorTabsRetainSelectionAndFile(t *testing.T) {
	app, session := newPencodeTestApp(t)
	m := session.active.model
	world := m.fontResources
	m.app.GetViewport = func() (int, int) { return 1440, 900 }
	app.World.InsertResource(scene.ViewportSize{Width: 1440, Height: 900, ScaleFactor: 1})
	file, project := m.activeFile(), m.activeProjectState()
	process := &extensions.ActionSession{}
	results := make(chan extensions.ActionResult, 1)
	process.Results = results
	m.actions.sessions = map[string]*extensions.ActionSession{"codex-test": process}
	t.Cleanup(func() { delete(m.actions.sessions, "codex-test") })
	show := func(id, title, text string) {
		t.Helper()
		results <- extensions.ActionResult{UI: &peb.UI{ID: id, Title: title, Kind: peb.EditorTab, View: &peb.EditorView{HTML: `<p>` + text + `</p><button data-ref="compose" type="button">继续对话</button>`, CSS: `p { color: var(--vscode-editor-foreground); }`, Events: []peb.EditorBinding{{Ref: "compose", Kind: "click"}}}}}
		languageInteractionStep(t, app)
	}
	show("one", "First task", "first reply")
	one := m.actions.ui.editor
	if one == nil || m.activeFile() != nil || project.Files[file.Path] != file || project.ActivePath != file.Path {
		t.Fatal("extension tab did not preserve the underlying document")
	}
	if node, ok := world.HTMLNode(m.surface, one.rootID); !ok {
		t.Fatal("chat missing from editor area")
	} else if bounds, ok := node.Bounds(); !ok || bounds.Width < 100 || bounds.Height < 100 {
		t.Fatalf("chat has no usable bounds: %+v", bounds)
	}
	show("two", "Second task", "second reply")
	two := m.actions.ui.editor
	show("one", "Renamed first task", "streamed first reply")
	if m.actions.ui.editor != two {
		t.Fatal("background reply stole tab selection")
	}
	show("one", "Renamed first task", "more background output")
	if m.actions.ui.editor != two {
		t.Fatal("retained background update stole tab selection")
	}
	var tabCount int
	for _, access := range world.Query[htmlui.Component[tabProps, struct{}]]() {
		p := access.Get().Props
		if p.Surface != nil {
			tabCount++
			if p.Surface == one && p.Name != "Renamed first task" {
				t.Fatal("tab title did not update")
			}
		}
	}
	if tabCount != 2 {
		t.Fatalf("got %d chat tabs", tabCount)
	}
	results <- extensions.ActionResult{UI: &peb.UI{ID: "one", Title: "Renamed first task", Kind: peb.EditorTab}}
	languageInteractionStep(t, app)
	if m.actions.ui.editor != one {
		t.Fatal("nil View did not reveal the existing tab")
	}
	m.selectProjectTab(project, file.Path)
	if m.actions.ui.editor != nil || m.activeFile() != file {
		t.Fatal("file tab did not restore source editing")
	}
	markPencodeRootDirtyByModel(world, m)
	setPencodeEditorValue(world, m.surface, m.activeContent())
	languageInteractionStep(t, app)
	sourceWait(t, app, m)
	settlePencodeHighlight(t, m)
	languageInteractionStep(t, app)
	root, _ := world.Get[htmlui.Component[appProps, appState]](m.root)
	editor, _ := world.Get[htmlui.Control](m.editor.control)
	show("one", "Renamed first task", "output while editing a file")
	currentRoot, _ := world.Get[htmlui.Component[appProps, appState]](m.root)
	currentEditor, _ := world.Get[htmlui.Control](m.editor.control)
	if m.activeFile() != file || currentRoot.State.Revision != root.State.Revision || currentEditor.RenderRevision != editor.RenderRevision {
		t.Fatalf("background chat update refreshed the active file editor: file retained %t, root %d -> %d, editor %d -> %d", m.activeFile() == file, root.State.Revision, currentRoot.State.Revision, editor.RenderRevision, currentEditor.RenderRevision)
	}
	m.selectExtensionTab(one)
	m.closeExtensionSurface(one, "button", false)
	if m.actions.ui.editor != two {
		t.Fatal("closing chat did not select the adjacent chat")
	}
	m.selectExtensionTab(two)
	m.clearExtensionUI("codex-test")
	if m.actions.ui.editor != nil || len(m.actions.ui.surfaces) != 0 {
		t.Fatal("unload left orphaned chat tabs")
	}
}

func TestExtensionEditorTabSteadyStateDoesNotAllocate(t *testing.T) {
	m := &workspaceModel{}
	s := &pencodeExtensionSurface{model: m, ui: peb.UI{Kind: peb.EditorTab}}
	m.actions.ui.editor = s
	if n := testing.AllocsPerRun(1000, func() {
		if !s.live() || m.activeFile() != nil {
			panic("wrong editor selection")
		}
	}); n != 0 {
		t.Fatalf("idle tab checks allocated %g times", n)
	}
	if !strings.Contains(m.workbenchTheme.resolveCSS("color: inherit"), "inherit") {
		t.Fatal("nil theme changed CSS")
	}
}

func TestInactiveProjectExtensionUpdatesStayWithTheirOwner(t *testing.T) {
	m, first := resourceTestModel(t)
	second := &pencodeProject{Path: t.TempDir()}
	m.projects = append(m.projects, second)
	makeSession := func() chan extensions.ActionResult {
		results := make(chan extensions.ActionResult, 1)
		m.actions.sessions = map[string]*extensions.ActionSession{"test": {Results: results}}
		return results
	}
	show := func(results chan extensions.ActionResult, title string) {
		results <- extensions.ActionResult{UI: &peb.UI{ID: "chat", Kind: peb.EditorTab, Title: title, View: &peb.EditorView{HTML: "<p>text</p>"}}}
		m.pollActions()
	}
	a := makeSession()
	m.activateProject(second)
	b := makeSession()
	show(a, "late first reply")
	if len(m.actions.ui.surfaces) != 0 || m.actions.ui.editor != nil {
		t.Fatal("background open reached the foreground")
	}
	show(b, "second")
	foreground := m.actions.ui.editor
	show(a, "first updated")
	if m.actions.ui.editor != foreground || foreground.ui.Title != "second" {
		t.Fatal("same-ID background update changed the foreground tab")
	}
	m.activateProject(first)
	if m.actions.ui.editor == foreground || m.actions.ui.editor.ui.Title != "first updated" {
		t.Fatal("first project's background update was lost")
	}
	m.activateProject(second)
	a <- extensions.ActionResult{UI: &peb.UI{ID: "chat", Close: true}}
	m.pollActions()
	if m.actions.ui.editor != foreground || len(first.view.actions.ui.surfaces) != 0 {
		t.Fatal("background close affected the wrong tab")
	}
}

func TestCodexConversationTabStaysInItsProject(t *testing.T) {
	app, m, _, _ := languageInteractionFixture(t)
	first := m.activeProjectState()
	second := &pencodeProject{Path: t.TempDir(), Name: "Second"}
	m.projects = append(m.projects, second)
	results := make(chan extensions.ActionResult, 1)
	m.actions.sessions = map[string]*extensions.ActionSession{"codex": {Results: results}}
	show := func(title string, busy, unread bool) {
		t.Helper()
		results <- extensions.ActionResult{UI: &peb.UI{ID: "composer", Kind: peb.EditorTab, Title: title, Busy: busy, Unread: unread,
			View: &peb.EditorView{HTML: "<p>Reply</p>"}}}
		languageInteractionStep(t, app)
	}
	show("First conversation", true, false)
	chat := m.actions.ui.editor
	tabID := "file-tab-close:" + chat.rootID
	editorContextBounds(t, m, tabID)
	m.activateProject(second)
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	if _, mounted := m.fontResources.HTMLNode(m.surface, tabID); mounted {
		t.Fatal("switching projects left the first conversation's tab visible")
	}
	show("Completed conversation", false, true)
	if _, mounted := m.fontResources.HTMLNode(m.surface, tabID); mounted || m.activeProjectState() != second || m.actions.ui.editor != nil {
		t.Fatal("a background conversation update surfaced in the active project")
	}
	m.activateProject(first)
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	editorContextBounds(t, m, tabID)
	if m.actions.ui.editor != chat || chat.ui.Title != "Completed conversation" || chat.ui.Busy || !chat.ui.Unread {
		t.Fatal("switching back lost the original conversation or its background update")
	}
}
