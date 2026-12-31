package workbench

import (
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func TestNarrowWorkbench(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	project := m.activeProjectState()
	step := func() { languageInteractionStep(t, app) }
	resize := func(w, h int) {
		m.app.GetViewport = func() (int, int) { return w, h }
		app.World.InsertResource(scene.ViewportSize{Width: float32(w), Height: float32(h), ScaleFactor: 1})
		for _, camera := range app.World.Query[scene.Camera]().All {
			camera.Mut().UpdateViewport(w, h)
		}
		step()
		step()
	}
	bounds := func(id string) htmlui.Rect { t.Helper(); return editorContextBounds(t, m, id) }
	finish := func() { m.resize.slideStart = time.Now().Add(-sidebarSlideDuration); step() }
	click := func(id string) { t.Helper(); editorContextClick(t, app, m, state, id); finish() }
	swipe := func(from, to float64) {
		state.Enqueue(input.Event{Kind: input.EventTouchStart, X: from, Y: 250})
		state.Enqueue(input.Event{Kind: input.EventTouchMove, X: to, Y: 251})
		state.Enqueue(input.Event{Kind: input.EventTouchEnd, X: to, Y: 251})
		step()
		finish()
	}
	m.sidebarWidthStyle = "width:310px;"
	m.bottom.heightStyle = "height:212px;max-height:75%;"
	for _, w := range []int{320, 350, 390, 430, 700, 767} {
		resize(w, 740)
		checkEditorStatus(t, m)
		ed := bounds("editor-panel")
		menu, projects, search := bounds("drawer-toggle"), bounds("project-switcher"), bounds("drawer-find")
		if ed.Width < float32(w-4) || ed.Height < 690 || menu.X+menu.Width > projects.X || projects.X+projects.Width > search.X || search.X+search.Width > float32(w) {
			t.Fatalf("%dpx layout: editor=%v menu=%v projects=%v search=%v", w, ed, menu, projects, search)
		}
		editorContextClick(t, app, m, state, "drawer-toggle")
		m.resize.slideStart = time.Now().Add(-sidebarSlideDuration / 2)
		step()
		if mid := bounds("navigation"); mid.X >= 0 || mid.X+mid.Width <= 0 {
			t.Fatalf("drawer not sliding: %+v", mid)
		}
		finish()
		nav, tree, bar := bounds("navigation"), bounds("sidebar"), bounds("drawer-bar")
		row := bounds(m.projectTreeRowID(project, "main.go"))
		if nav.X != 0 || nav.Width > float32(w-42) || tree.X+tree.Width > nav.X+nav.Width+1 || tree.X < bar.X+bar.Width || row.Height != 44 || ed != bounds("editor-panel") {
			t.Fatalf("%dpx drawer: navigation=%v tree=%v bar=%v row=%v", w, nav, tree, bar, row)
		}
		state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: float64(w - 20), Y: 225})
		state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: float64(w - 20), Y: 225})
		step()
		finish()
		if m.drawer.open {
			t.Fatal("shade didn't dismiss drawer")
		}
	}
	resize(768, 740)
	if m.drawer.narrow || bounds("sidebar").Width != 310 {
		t.Fatal("768px should use the desktop sidebar")
	}
	resize(350, 740)
	click("drawer-toggle")
	click("sidebar-collapse")
	if m.drawer.open {
		t.Fatal("collapse button did not close the drawer")
	}
	swipe(5, 110)
	if !m.drawer.open {
		t.Fatal("edge swipe did not open navigation")
	}
	swipe(215, 85)
	if m.drawer.open {
		t.Fatal("swipe did not close navigation")
	}
	swipe(90, 230)
	if m.drawer.open {
		t.Fatal("a swipe inside the editor opened navigation")
	}
	click("drawer-toggle")
	click("drawer-tools")
	if tools := bounds("drawer-actions"); tools.Width < 245 {
		t.Fatalf("tools squeezed by hidden file tree: %v", tools)
	}
	click("drawer-status-output")
	if m.drawer.open || m.bottom.active != pencodePanelOutput {
		t.Fatalf("failed to open output: %+v %v", m.drawer, m.bottom.active)
	}
	if panel := bounds("bottom-panel"); panel.Height < 680 || panel.Width < 340 {
		t.Fatalf("output not fullscreen: %+v", panel)
	}
	click("drawer-toggle")
	click("drawer-file-tree")
	click(m.projectTreeRowID(project, "main.go"))
	if m.drawer.open || m.bottom.active != pencodePanelClosed {
		t.Fatal("opening a file did not return to editor")
	}
	click("drawer-find")
	if !m.quickOpen || !m.drawer.open {
		t.Fatalf("search failed %v %+v", m.quickOpen, m.drawer)
	}
	if quick := bounds("quick-open-panel"); quick.Height < 690 || quick.X < 44 || quick.X+quick.Width > 308 {
		t.Fatalf("quick search left the drawer: %+v", quick)
	}
	resize(350, 340)
	if quick := bounds("quick-open-panel"); quick.Height > 294 || quick.Height < 285 {
		t.Fatalf("quick search did not follow keyboard: %+v", quick)
	}
	resize(350, 740)
	state.Enqueue(input.Event{Kind: input.EventTextInput, Text: "main.go"})
	step()
	settleQuick(t, m)
	markPencodeRootDirtyByModel(m.fontResources, m)
	step()
	if m.quickCount == 0 || m.quickMatches[0] != "main.go" {
		t.Fatalf("file search failed: %q %d matches", m.quickQuery, m.quickCount)
	}
	click("quick-row-0")
	if m.quickOpen || m.drawer.open || m.activePath != "main.go" {
		t.Fatal("quick result did not return to editor")
	}
	click("drawer-toggle")
	click("drawer-tools")
	click("drawer-open-settings")
	if !m.settingsOpen || m.drawer.open {
		t.Fatal("settings didn't open")
	}
	if b := bounds("settings-panel"); b.Width < 348 || b.Height < 738 {
		t.Fatalf("settings not fullscreen: %v", b)
	}
	m.settingsOpen = false
	markPencodeRootDirtyByModel(m.fontResources, m)
	step()
	click("drawer-toggle")
	click("drawer-status-debug")
	if m.bottom.active != pencodePanelDebug || bounds("bottom-panel").Height < 690 {
		t.Fatal("debugger not fullscreen")
	}
	resize(844, 390)
	resize(350, 740)
	for entity, access := range app.World.Query[scene.RoundedClip2D]().All {
		mask := access.Get()
		if clip, ok := app.World.Get[scene.ClipRect2D](entity); ok && clip.Height > 650 && mask.Height < clip.Height {
			t.Fatalf("portrait content clipped by landscape mask: %+v clip=%+v", mask, clip)
		}
	}
	click("drawer-toggle")
	click("drawer-status-source-control")
	if m.bottom.active != pencodePanelSourceControl || bounds("bottom-panel").Height < 690 {
		t.Fatal("source control not fullscreen")
	}
	click("drawer-toggle")
	click("drawer-code-graph")
	if m.drawer.open || m.bottom.active != pencodePanelClosed || m.sourceState().Active != "code-graph" {
		t.Fatal("code graph did not open in the editor")
	}
	click("drawer-toggle")
	click("drawer-status-source-control")
	resize(1280, 800)
	if m.drawer.narrow || project.sidebarCollapsed || bounds("sidebar").Width != 310 || bounds("bottom-panel").Height != 212 {
		t.Fatal("desktop preferences were lost")
	}
	for _, id := range []string{"drawer-actions", "drawer-shade", "drawer-bar", "sidebar-collapse"} {
		node, _ := m.fontResources.HTMLNode(m.surface, id)
		if rect, ok := node.Bounds(); ok {
			t.Fatalf("%s still covers desktop at %v", id, rect)
		}
	}
	click("sc-panel-close")
	if m.bottom.active != pencodePanelClosed {
		t.Fatal("desktop panel did not receive click")
	}
}
