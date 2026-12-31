package workbench

import (
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

func TestWorkbenchResize(t *testing.T) {
	for _, zoom := range []int{100, 150, 70} {
		t.Run(strconv.Itoa(zoom), func(t *testing.T) {
			app, model, _, state := languageInteractionFixture(t)
			world := model.fontResources
			model.setZoom(world, zoom)
			model.bottom.active = pencodePanelOutput
			markPencodeRootDirtyByModel(world, model)
			languageInteractionStep(t, app)
			languageInteractionStep(t, app)
			scale := float64(zoom) / 100
			drag := func(ref string, dx, dy float64, coalesced bool) {
				t.Helper()
				b := editorContextBounds(t, model, ref)
				x, y := float64(b.X+b.Width/2)*scale, float64(b.Y+b.Height/2)*scale
				state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
				if !coalesced {
					languageInteractionStep(t, app)
				}
				state.Enqueue(input.Event{Kind: input.EventMouseMove, X: x + dx*scale, Y: y + dy*scale})
				if !coalesced {
					languageInteractionStep(t, app)
				}
				state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x + dx*scale, Y: y + dy*scale})
				languageInteractionStep(t, app)
				languageInteractionStep(t, app)
				if model.resize.target != pencodeResizeNone {
					t.Fatal("release left a resize active")
				}
			}
			before := editorContextBounds(t, model, "sidebar")
			editor := editorContextBounds(t, model, "editor-body")
			workspace := editorContextBounds(t, model, "workspace")
			bar := editorContextBounds(t, model, "activity-bar")
			if _, ok := model.fontResources.HTMLNode(model.surface, "file-tree"); ok {
				t.Fatal("sidebar button still in title bar")
			}
			graph := editorContextBounds(t, model, "code-graph")
			tabs := editorContextBounds(t, model, "project-tabs")
			if workspace.X != before.X || before.X+before.Width >= editor.X || bar.Y+bar.Height > workspace.Y ||
				graph.X != bar.X ||
				graph.Width != 28 || graph.Height != 28 || graph.X+graph.Width >= tabs.X || graph.Y != tabs.Y {
				t.Fatalf("activity bar layout: workspace=%v editor=%v bar=%v graph=%v", workspace, editor, bar, graph)
			}
			drag("sidebar-resize", 80, 0, false)
			after := editorContextBounds(t, model, "sidebar")
			nextEditor := editorContextBounds(t, model, "editor-body")
			if math.Abs(float64(after.Width-before.Width)-80) > 1 || math.Abs(float64(editor.Width-nextEditor.Width)-80) > 1 {
				t.Fatalf("sidebar drag did not resize both panes: sidebar %v -> %v, editor %v -> %v", before, after, editor, nextEditor)
			}
			drag("sidebar-resize", -40, 0, true)
			if next := editorContextBounds(t, model, "sidebar"); math.Abs(float64(next.Width-after.Width)+40) > 1 {
				t.Fatalf("coalesced drag did not use the press origin: %v -> %v", after, next)
			}
			drag("sidebar-resize", -1000, 0, false)
			if next := editorContextBounds(t, model, "sidebar"); next.Width < 220 || next.Width > 221 {
				t.Fatalf("sidebar minimum width: %v", next)
			}
			before = editorContextBounds(t, model, "bottom-panel")
			editor = editorContextBounds(t, model, "editor-body")
			handle := editorContextBounds(t, model, "panel-resize")
			if handle.Y < editor.Y+editor.Height-1 || handle.Y+handle.Height > before.Y+1 {
				t.Fatalf("horizontal handle is outside the gap: editor=%v handle=%v panel=%v", editor, handle, before)
			}
			drag("panel-resize", 0, -60, false)
			after = editorContextBounds(t, model, "bottom-panel")
			nextEditor = editorContextBounds(t, model, "editor-body")
			if math.Abs(float64(after.Height-before.Height)-60) > 1 || math.Abs(float64(editor.Height-nextEditor.Height)-60) > 1 {
				t.Fatalf("panel drag did not resize both panes: panel %v -> %v, editor %v -> %v", before, after, editor, nextEditor)
			}
			drag("panel-resize", 0, 30, true)
			if next := editorContextBounds(t, model, "bottom-panel"); math.Abs(float64(next.Height-after.Height)+30) > 1 {
				t.Fatalf("coalesced panel drag: %v -> %v", after, next)
			}
			model.toggleSidebar()
			if distance := model.resize.slideDistance; distance != editorContextBounds(t, model, "sidebar").Width {
				t.Fatalf("slide distance after resizing = %g", distance)
			}
			model.bottom.active = pencodePanelClosed
			markPencodeRootDirtyByModel(world, model)
			languageInteractionStep(t, app)
			languageInteractionStep(t, app)
			for _, ref := range []string{"sidebar-resize", "panel-resize"} {
				node, _ := world.HTMLNode(model.surface, ref)
				if b, ok := node.Bounds(); ok && b.Width > 0 && b.Height > 0 {
					t.Fatalf("hidden pane retained its handle: %s %v", ref, b)
				}
			}
		})
	}
}

func TestSidebarDragDuringTabAnimation(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	if err := m.applyExtensionUI("chat", &extensions.ActionSession{}, peb.UI{
		ID: "chat", Kind: peb.EditorTab, Title: "Chat", Busy: true,
		View: &peb.EditorView{HTML: `<main data-pencode-layout="fill"><p>Working</p></main>`},
	}); err != nil {
		t.Fatal(err)
	}
	markPencodeRootDirtyByModel(m.fontResources, m)
	sourceWait(t, app, m)
	languageInteractionStep(t, app)
	revision := m.sourceState().RenderRevision
	handle := editorContextBounds(t, m, "sidebar-resize")
	editor := editorContextBounds(t, m, "editor-body")
	scale := float64(m.settings.Zoom) / 100
	x, y := float64(handle.X+handle.Width/2), float64(handle.Y+handle.Height/2)
	state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x * scale, Y: y * scale})
	languageInteractionStep(t, app)
	for _, dx := range []float32{32, 78, 12, -24, -24, 0} {
		state.Enqueue(input.Event{Kind: input.EventMouseMove, X: (x + float64(dx)) * scale, Y: y * scale})
		languageInteractionStep(t, app)
		divider := editorContextBounds(t, m, "sidebar-resize")
		body := editorContextBounds(t, m, "editor-body")
		if divider.X != handle.X+dx || body.X != editor.X+dx || body.Width != editor.Width-dx {
			t.Fatalf("drag by %g: divider=%v editor=%v", dx, divider, body)
		}
		if state.Cursor() != input.CursorEWResize {
			t.Fatalf("drag by %g changed the resize cursor to %s", dx, state.Cursor())
		}
		if !htmlui.Animating(app.World) || m.resize.target != pencodeResizeSidebar || m.sourceState().RenderRevision != revision {
			t.Fatalf("drag by %g interrupted the animation or refreshed unrelated content", dx)
		}
	}
	state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: (x + 16) * scale, Y: y * scale})
	languageInteractionStep(t, app)
	if m.resize.target != pencodeResizeNone || editorContextBounds(t, m, "sidebar-resize").X != handle.X+16 {
		t.Fatal("release lost the final drag position")
	}
	state.Enqueue(input.Event{Kind: input.EventMouseMove, X: (x + 64) * scale, Y: y * scale})
	languageInteractionStep(t, app)
	if state.Cursor() == input.CursorEWResize {
		t.Fatal("release kept the resize cursor over the editor")
	}
}

func TestWorkbenchResizeIdleAllocations(t *testing.T) {
	app, model, _, state := languageInteractionFixture(t)
	state.Enqueue(input.Event{Kind: input.EventMouseMove, X: 280, Y: 200})
	languageInteractionStep(t, app)
	world := model.fontResources
	if n := testing.AllocsPerRun(100, func() { model.updateWorkbenchResize(world, state) }); n != 0 {
		t.Fatalf("idle resize allocated %g times", n)
	}
	state.PressMouse(input.MouseLeft, 280, 200)
	state.EndFrame()
	for _, target := range []pencodeResizeTarget{pencodeResizeSidebar, pencodeResizeBottom} {
		model.resize = pencodeWorkbenchResize{target: target, origin: 280, size: 270}
		model.bottom.active = pencodePanelOutput
		model.updateWorkbenchResize(world, state)
		if model.resize.target != target {
			t.Fatal("stationary drag lost its target")
		}
		if n := testing.AllocsPerRun(100, func() {
			if model.updateWorkbenchResize(world, state) != 0 {
				t.Fatal("stationary drag requested another render")
			}
		}); n != 0 {
			t.Fatalf("stationary resize allocated %g times", n)
		}
	}
	model.toggleSidebar()
	if n := testing.AllocsPerRun(100, func() {
		for elapsed := sidebarSlideStep; elapsed < sidebarSlideDuration; elapsed += sidebarSlideStep {
			model.updateSidebarSlide(world, model.resize.slideStart.Add(elapsed))
		}
	}); n != 0 {
		t.Fatalf("warm sidebar slide allocated %g times", n)
	}
}

func checkActivityButton(t *testing.T, model *workspaceModel, ref, attr, source string, active bool) {
	t.Helper()
	button, _ := model.fontResources.HTMLNode(model.surface, ref)
	icon, _ := model.fontResources.HTMLNode(model.surface, ref+"-icon")
	foreground := "activityBar.inactiveForeground"
	if active {
		foreground = "activityBar.foreground"
	}
	if value, _ := button.Attribute(attr); value != strconv.FormatBool(active) {
		t.Fatalf("%s %s = %q, want %t", ref, attr, value, active)
	}
	if src, _ := icon.Attribute("src"); src != model.themedIcon(source, foreground) || src == source {
		t.Fatalf("%s icon = %q, want %s", ref, src, foreground)
	}
}

func TestSidebarCollapseAndExpand(t *testing.T) {
	app, model, _, _ := languageInteractionFixture(t)
	first := model.activeProjectState()
	model.sidebarWidthStyle = "width:310px;"
	markPencodeRootDirtyByModel(model.fontResources, model)
	languageInteractionStep(t, app)
	before := editorContextBounds(t, model, "editor-body")
	bar := editorContextBounds(t, model, "activity-bar")
	checkTree := func(expanded bool) {
		t.Helper()
		if model.sidebarHidden() == expanded {
			t.Fatal("sidebar visibility did not change")
		}
		if next := editorContextBounds(t, model, "activity-bar"); next != bar {
			t.Fatalf("activity bar moved: %v -> %v", bar, next)
		}
	}
	checkTree(true)
	model.runShortcut(model.fontResources, pencodeShortcutSidebar)
	markPencodeRootDirtyByModel(model.fontResources, model)
	languageInteractionStep(t, app)
	if !model.sidebarHidden() {
		t.Fatal("collapse button did not hide sidebar")
	}
	model.resize.slideStart = time.Now().Add(-sidebarSlideDuration / 2)
	languageInteractionStep(t, app)
	during := editorContextBounds(t, model, "editor-body")
	if sidebar := editorContextBounds(t, model, "sidebar"); sidebar.X >= 0 || sidebar.Width != 310 || during.Width <= before.Width {
		t.Fatalf("sidebar did not slide with the editor: sidebar=%v editor=%v -> %v", sidebar, before, during)
	}
	model.resize.slideStart = time.Now().Add(-sidebarSlideDuration)
	languageInteractionStep(t, app)
	for _, ref := range []string{"sidebar", "sidebar-resize"} {
		node, _ := model.fontResources.HTMLNode(model.surface, ref)
		if _, visible := node.Bounds(); visible {
			t.Fatalf("%s still occupies layout", ref)
		}
	}
	collapsed := editorContextBounds(t, model, "editor-body")
	checkTree(false)
	if collapsed.X != editorContextBounds(t, model, "workspace").X || collapsed.Width <= during.Width || collapsed.Width-before.Width != 310+6 {
		t.Fatalf("collapsing sidebar did not release its full width: %v -> %v", before, collapsed)
	}
	if err := loadProjectAndWait(t, model, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	markPencodeRootDirtyByModel(model.fontResources, model)
	languageInteractionStep(t, app)
	if model.sidebarHidden() {
		t.Fatal("new project inherited the previous project's collapsed sidebar")
	}
	editorContextBounds(t, model, "sidebar")
	model.activateProject(first)
	markPencodeRootDirtyByModel(model.fontResources, model)
	languageInteractionStep(t, app)
	checkTree(false)
	model.runShortcut(model.fontResources, pencodeShortcutSidebar)
	markPencodeRootDirtyByModel(model.fontResources, model)
	languageInteractionStep(t, app)
	if model.sidebarHidden() || model.sidebarWidthStyle != "width:310px;" {
		t.Fatal("expanding sidebar lost visibility or width")
	}
	model.resize.slideStart = time.Now().Add(-sidebarSlideDuration / 2)
	languageInteractionStep(t, app)
	opening := editorContextBounds(t, model, "editor-body")
	if sidebar := editorContextBounds(t, model, "sidebar"); sidebar.X >= 0 || sidebar.Width != 310 || opening.Width <= before.Width || opening.Width >= collapsed.Width {
		t.Fatalf("sidebar did not slide open with the editor: sidebar=%v editor=%v -> %v", sidebar, collapsed, opening)
	}
	model.resize.slideStart = time.Now().Add(-sidebarSlideDuration)
	languageInteractionStep(t, app)
	editorContextBounds(t, model, "sidebar-resize")
	checkTree(true)
	after := editorContextBounds(t, model, "editor-body")
	if math.Abs(float64(after.Width-before.Width)) > 1 {
		t.Fatal("expanded layout did not restore editor width")
	}
}

func TestInterruptSidebarCollapse(t *testing.T) {
	app, model, _, _ := languageInteractionFixture(t)
	model.app.GetViewport = func() (int, int) { return 1200, 900 }
	model.setZoom(model.fontResources, 150)
	languageInteractionStep(t, app)
	before := editorContextBounds(t, model, "sidebar")
	model.runShortcut(model.fontResources, pencodeShortcutSidebar)
	markPencodeRootDirtyByModel(model.fontResources, model)
	languageInteractionStep(t, app)
	if before.Width != 220 || model.resize.slideDistance != before.Width {
		t.Fatalf("responsive sidebar width = %g, slide distance = %g", before.Width, model.resize.slideDistance)
	}
	model.resize.slideStart = time.Now().Add(-sidebarSlideDuration / 2)
	languageInteractionStep(t, app)
	midway := editorContextBounds(t, model, "sidebar")
	model.runShortcut(model.fontResources, pencodeShortcutSidebar)
	markPencodeRootDirtyByModel(model.fontResources, model)
	languageInteractionStep(t, app)
	if reversing := editorContextBounds(t, model, "sidebar"); reversing.X < midway.X || reversing.X >= before.X {
		t.Fatalf("sidebar jumped when reversing: %v -> %v", midway, reversing)
	}
	model.resize.slideStart = time.Now().Add(-sidebarSlideDuration)
	languageInteractionStep(t, app)
	if after := editorContextBounds(t, model, "sidebar"); after != before || model.resize.slideDistance != 0 {
		t.Fatalf("reopening during collapse failed to restore sidebar: %v -> %v", before, after)
	}
}
