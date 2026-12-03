package workbench

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/onix-engine/onix"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

func tabContextRightClick(t *testing.T, app *onix.App, m *workspaceModel, state *input.State, ref string) {
	t.Helper()
	r := editorContextBounds(t, m, ref)
	scroll := m.fontResources.Ref[scene.UIScroll](m.tabScroll.area)
	scale := float64(m.settings.Zoom) / 100
	x, y := float64(r.X+scroll.Position.X()+r.Width/2)*scale, float64(r.Y+r.Height/2)*scale
	state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseRight, X: x, Y: y})
	state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseRight, X: x, Y: y})
	languageInteractionStep(t, app)
	languageInteractionStep(t, app)
}

func TestExtensionAndFileTabsFollowOpenOrder(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	project, first := m.activeProjectState(), m.activePath
	const second = "second.txt"
	if err := os.WriteFile(filepath.Join(project.Path, second), []byte(second), 0644); err != nil {
		t.Fatal(err)
	}
	process := &extensions.ActionSession{}
	show := func(id, title string) {
		t.Helper()
		if err := m.applyExtensionUI("test", process, peb.UI{ID: id, Kind: peb.EditorTab, Title: title, View: &peb.EditorView{HTML: "<p>tool</p>"}}); err != nil {
			t.Fatal(err)
		}
	}

	show("one", "One")
	one := m.actions.ui.editor
	openFileAndWait(t, m, second)
	show("two", "Two")
	two := m.actions.ui.editor
	show("one", "Updated")
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)

	lastX := float32(-1)
	for _, id := range []string{project.Path + ":" + first, one.rootID, project.Path + ":" + second, two.rootID} {
		x := editorContextBounds(t, m, "file-tab-close:"+id).X
		if x <= lastX {
			t.Fatalf("tab %q at x=%g should follow x=%g", id, x, lastX)
		}
		lastX = x
	}

	m.runShortcut(m.fontResources, pencodeShortcutPrevious)
	if m.activeFile() != project.Files[second] {
		t.Fatal("previous tab from the second extension should be the second file")
	}
	m.runShortcut(m.fontResources, pencodeShortcutPrevious)
	if m.actions.ui.editor != one {
		t.Fatal("previous tab from the second file should be the first extension")
	}
	m.runShortcut(m.fontResources, pencodeShortcutNext)
	m.closeTab(second)
	if m.actions.ui.editor != two {
		t.Fatal("closing the middle file should select the extension on its right")
	}
	openFileAndWait(t, m, second)
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	tabContextRightClick(t, app, m, state, "file-tab:"+one.rootID)
	editorContextClick(t, app, m, state, "tab-context-right")
	if len(m.actions.ui.surfaces) != 1 || m.actions.ui.editor != one || !slices.Equal(project.Tabs, []string{first}) {
		t.Fatalf("close right of first extension left files %v and %d extension tabs", project.Tabs, len(m.actions.ui.surfaces))
	}
}

func TestClosingExtensionSelectsFileInTheSameWorkspace(t *testing.T) {
	s, m := externalTestSession(t)
	open := func() *pencodeProject {
		root := t.TempDir()
		resourceTestWrite(t, &pencodeProject{Path: root}, "same.txt", root)
		s.OpenPaths(root, filepath.Join(root, "same.txt"))
		settleExternalPaths(t, s, m)
		return m.activeProjectState()
	}
	first := open()
	if err := m.applyExtensionUI("test", &extensions.ActionSession{}, peb.UI{ID: "tool", Kind: peb.EditorTab, View: &peb.EditorView{HTML: "<p>tool</p>"}}); err != nil {
		t.Fatal(err)
	}
	tool := m.actions.ui.editor
	second := open()
	if got := slices.Collect(m.editorTabs()); !slices.Equal(got, []pencodeEditorTab{{project: second, path: "same.txt"}}) {
		t.Fatalf("second workspace showed another workspace's tabs: %v", got)
	}
	m.activateProject(first)
	want := []pencodeEditorTab{{project: first, path: "same.txt"}, {surface: tool}}
	if got := slices.Collect(m.editorTabs()); !slices.Equal(got, want) {
		t.Fatalf("wrong file and extension order: %v", got)
	}
	m.closeExtensionSurface(tool, "button", true)
	if m.activeProjectState() != first || m.activeFile() != first.Files["same.txt"] || len(m.projectActions(first).ui.surfaces) != 0 {
		t.Fatal("closing the extension should select the neighboring file in the current workspace")
	}
}

func TestPreviewReplacementKeepsPositionBetweenExtensionTabs(t *testing.T) {
	p := &pencodeProject{}
	m := &workspaceModel{projects: []*pencodeProject{p}}
	m.syncActiveProjectFields()
	show := func(id string) *pencodeExtensionSurface {
		t.Helper()
		if err := m.applyExtensionUI("test", &extensions.ActionSession{}, peb.UI{ID: id, Kind: peb.EditorTab, View: &peb.EditorView{HTML: "<p>tool</p>"}}); err != nil {
			t.Fatal(err)
		}
		return m.actions.ui.editor
	}
	left := show("left")
	acceptProjectFile(p, "old.txt", true, nil, "")
	right := show("right")
	acceptProjectFile(p, "new.txt", true, nil, "")
	want := []pencodeEditorTab{{surface: left}, {project: p, path: "new.txt"}, {surface: right}}
	if tabs := slices.Collect(m.editorTabs()); !slices.Equal(tabs, want) {
		t.Fatalf("preview moved in the strip: %v", tabs)
	}
	if n := testing.AllocsPerRun(100, func() {
		for range m.editorTabs() {
		}
	}); n != 0 {
		t.Fatalf("walking the tab strip allocated %g times", n)
	}
}

func TestTabContextAllEditorKinds(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	p, s := m.activeProjectState(), m.sourceState()
	s.Snapshot.Repository.Root = filepath.Join(p.Path, "nested")
	for _, kind := range []string{"changes", "staged", "history", "merge"} {
		s.Tabs = append(s.Tabs, &sourceTab{Key: kind, Path: "file.go", Kind: kind, Revision: "0123456789abcdef"})
	}
	if err := m.applyExtensionUI("test", &extensions.ActionSession{}, peb.UI{ID: "tool", Title: "Tool", Kind: peb.EditorTab, View: &peb.EditorView{HTML: `<p>tool</p>`}}); err != nil {
		t.Fatal(err)
	}
	surface := m.actions.ui.editor
	clipboard := ""
	state.SetClipboard(testClipboardWriter(&clipboard), func() (string, bool) { return clipboard, true })
	for _, zoom := range []int{100, 150, 70} {
		m.settings.Zoom = zoom
		for _, tab := range s.Tabs {
			m.actions.ui.editor = nil
			s.Active = tab.Key
			markPencodeRootDirtyByModel(m.fontResources, m)
			languageInteractionStep(t, app)
			tabContextRightClick(t, app, m, state, "sc-tab-group:"+tab.Key)
			if !m.tabContext.open || m.tabContext.source != tab || s.Active != tab.Key {
				t.Fatalf("%s tab not targeted at zoom %d: %+v", tab.Kind, zoom, m.tabContext)
			}
			local, _ := m.fontResources.Resource[*input.State]()
			if n := testing.AllocsPerRun(100, func() { m.updateTabContext(m.fontResources, local) }); n != 0 {
				t.Fatalf("idle comparison context allocated %g times", n)
			}
			editorContextClick(t, app, m, state, "tab-context-copy-path")
			if clipboard != filepath.Join(p.Path, "nested", "file.go") {
				t.Fatalf("comparison absolute path: %q", clipboard)
			}
			tabContextRightClick(t, app, m, state, "sc-tab-group:"+tab.Key)
			editorContextClick(t, app, m, state, "tab-context-copy-relative")
			if clipboard != "nested/file.go" {
				t.Fatalf("comparison relative path: %q", clipboard)
			}
		}
		m.selectExtensionTab(surface)
		markPencodeRootDirtyByModel(m.fontResources, m)
		languageInteractionStep(t, app)
		tabContextRightClick(t, app, m, state, "active-tab")
		if !m.tabContext.open || m.tabContext.surface != surface || m.tabContextEnabled(5) || m.tabContextEnabled(6) || !m.tabContextEnabled(2) {
			t.Fatalf("extension context has wrong target/actions: %+v", m.tabContext)
		}
		m.tabContext.open = false
	}
	// A background extension tab must not change the selected file.
	m.selectProjectTab(p, p.ActivePath)
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	tabContextRightClick(t, app, m, state, "file-tab:"+surface.rootID)
	if !m.tabContext.open || m.tabContext.surface != surface || m.actions.ui.editor != nil {
		t.Fatal("right-click selected the background extension")
	}
	editorContextClick(t, app, m, state, "tab-context-close")
	if slices.Contains(m.actions.ui.surfaces, surface) || len(s.Tabs) != 4 {
		t.Fatal("extension close affected comparisons")
	}
}

func mixedEditorTabs(t *testing.T) (*workspaceModel, *pencodeProject, *pencodeExtensionSurface) {
	t.Helper()
	p := &pencodeProject{Path: t.TempDir(), Tabs: []string{"a.go", "b.go"}, ActivePath: "a.go", Files: map[string]*openFile{
		"a.go": {Path: "a.go", Name: "a.go"}, "b.go": {Path: "b.go", Name: "b.go"},
	}}
	m := &workspaceModel{projects: []*pencodeProject{p}}
	m.syncActiveProjectFields()
	tool := &pencodeExtensionSurface{project: m.activeProjectState(), model: m, session: &extensions.ActionSession{}, ui: peb.UI{ID: "tool", Kind: peb.EditorTab}}
	panel := &pencodeExtensionSurface{project: m.activeProjectState(), model: m, ui: peb.UI{Kind: peb.Panel}}
	m.actions.ui.surfaces = []*pencodeExtensionSurface{panel, tool}
	p.sourceControl.Tabs = []*sourceTab{{Key: "diff", Kind: "changes"}, {Key: "merge", Kind: "merge"}}
	return m, p, tool
}

func TestMixedEditorTabCloseActions(t *testing.T) {
	for _, tc := range []struct {
		want   []string
		action pencodeCloseAction
	}{
		{action: pencodeCloseTab, want: []string{"a.go", "b.go", "diff", "merge"}},
		{action: pencodeCloseOtherTabs, want: []string{"tool"}},
		{action: pencodeCloseRightTabs, want: []string{"a.go", "b.go", "tool"}},
		{action: pencodeCloseSavedTabs, want: nil},
		{action: pencodeCloseAllTabs, want: nil},
	} {
		t.Run(pencodeTabContextActions[int(tc.action)-1].ref, func(t *testing.T) {
			m, _, tool := mixedEditorTabs(t)
			m.closeEditorTabs(tc.action, pencodeEditorTab{surface: tool})
			var got []string
			for tab := range m.editorTabs() {
				switch {
				case tab.surface != nil:
					got = append(got, tab.surface.ui.ID)
				case tab.source != nil:
					got = append(got, tab.source.Key)
				default:
					got = append(got, tab.path)
				}
			}
			if !slices.Equal(got, tc.want) || len(m.actions.ui.surfaces) == 0 || m.actions.ui.surfaces[0].ui.Kind != peb.Panel {
				t.Fatalf("remaining tabs=%v, want=%v; panel must remain", got, tc.want)
			}
		})
	}
}

func TestMixedEditorCloseWaitsForDirtyFileAndComparisonDecisions(t *testing.T) {
	m, p, _ := mixedEditorTabs(t)
	p.Files["a.go"].Dirty = true
	p.sourceControl.Tabs[0].Result = "unsaved"
	closeAll := func() { m.closeEditorTabs(pencodeCloseAllTabs, pencodeEditorTab{project: p, path: "a.go"}) }
	unchanged := func() {
		t.Helper()
		if len(p.Tabs) != 2 || len(p.sourceControl.Tabs) != 2 || len(m.actions.ui.surfaces) != 2 || !p.Files["a.go"].Dirty {
			t.Fatal("cancelled close changed tabs or dirty contents")
		}
	}
	closeAll()
	if m.closing.action != pencodeCloseAllTabs || len(m.closing.targets) != 1 {
		t.Fatal("dirty file was not prompted")
	}
	m.clearCloseRequest()
	unchanged()
	closeAll()
	m.resolveClose(false)
	if p.sourceControl.Prompt != "discard-tabs" {
		t.Fatal("dirty comparison was not prompted")
	}
	m.sourceAction("sc-prompt-cancel")
	unchanged()
	closeAll()
	m.resolveClose(false)
	m.sourceAction("sc-prompt-confirm")
	if len(p.Tabs) != 0 || len(p.sourceControl.Tabs) != 0 || len(m.actions.ui.surfaces) != 1 {
		t.Fatal("confirmed close did not remove all editor tabs")
	}
}

func TestExtensionTabCloseInterceptionForEveryUserAction(t *testing.T) {
	for _, action := range []string{"button", "shortcut", "context", "all"} {
		t.Run(action, func(t *testing.T) {
			app, m, _, state := languageInteractionFixture(t)
			if err := m.applyExtensionUI("test", &extensions.ActionSession{}, peb.UI{ID: "task", Title: "Task", Kind: peb.EditorTab, InterceptClose: true, Busy: true, View: &peb.EditorView{HTML: `<p>running</p>`}}); err != nil {
				t.Fatal(err)
			}
			s := m.actions.ui.editor
			markPencodeRootDirtyByModel(m.fontResources, m)
			languageInteractionStep(t, app)
			switch action {
			case "button":
				editorContextClick(t, app, m, state, "file-tab-close:"+s.rootID)
			case "shortcut":
				m.runShortcut(m.fontResources, pencodeShortcutClose)
			case "context":
				tabContextRightClick(t, app, m, state, "active-tab")
				editorContextClick(t, app, m, state, "tab-context-close")
			case "all":
				m.closeEditorTabs(pencodeCloseAllTabs, pencodeEditorTab{surface: s})
			}
			if !slices.Contains(m.actions.ui.surfaces, s) || m.actions.ui.editor != s {
				t.Fatal("tab closed before the extension accepted")
			}
			if err := m.applyExtensionUI("test", s.session, peb.UI{ID: "task", Close: true}); err != nil {
				t.Fatal(err)
			}
			if slices.Contains(m.actions.ui.surfaces, s) {
				t.Fatal("extension approval did not close the tab")
			}
		})
	}
}
