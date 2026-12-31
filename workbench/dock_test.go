package workbench

import (
	"math"
	"strings"
	"testing"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/actions"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

func TestDockWorkbench(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	step := func() { languageInteractionStep(t, app) }
	bounds := func(id string) htmlui.Rect { t.Helper(); return editorContextBounds(t, m, id) }
	m.setZoom(m.fontResources, 125)
	markPencodeRootDirtyByModel(m.fontResources, m)
	step()
	step()
	start := func(ref string) {
		x, y := fileDragPoint(t, m, ref)
		state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
	}
	move := func(x, y float32) {
		state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(x) * 1.25, Y: float64(y) * 1.25})
		step()
	}
	release := func() { fileDragRelease(t, app, state) }
	area := bounds("workspace")
	start("status-output")
	move(area.X+area.Width-4, area.Y+area.Height/2)
	preview := bounds("dock-preview")
	step()
	if n := testing.AllocsPerRun(100, func() {
		if m.updateDockDrag(m.fontResources, state) {
			t.Fatal("unchanged preview requested another frame")
		}
	}); n != 0 {
		t.Fatalf("stationary dock drag allocated %g times", n)
	}
	release()
	if !m.dock.layout.valid() || m.bottom.active != pencodePanelOutput {
		t.Fatalf("dock failed: %+v, %v", m.dock, m.bottom.active)
	}
	side, ed, tools := bounds("sidebar"), bounds("editor-panel"), bounds("bottom-panel")
	group := dockUnion(tools, bounds("statusbar"))
	if math.Abs(float64(preview.X-group.X)) > 0.1 || math.Abs(float64(preview.Width-group.Width)) > 0.1 || preview.Height != group.Height {
		t.Fatalf("preview=%v, docked=%v", preview, tools)
	}
	if tools.X < ed.X+ed.Width || ed.X < side.X+side.Width || tools.Height != ed.Height || tools.Height < area.Height-40 {
		t.Fatalf("right dock: side=%v editor=%v tools=%v", side, ed, tools)
	}
	h := bounds("panel-resize")
	start("panel-resize")
	move(h.X+h.Width/2-55, h.Y+h.Height/2)
	release()
	if w := bounds("bottom-panel").Width; w < tools.Width+54 || w > tools.Width+56 {
		t.Fatalf("resize: %v -> %v", tools, bounds("bottom-panel"))
	}
	saved := m.dock.layout
	start("panel-grip")
	move(area.X+4, area.Y+200)
	bounds("dock-preview")
	state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyEscape})
	state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyEscape})
	step()
	release()
	if m.dock.layout != saved || m.dock.preview != "" || m.bottom.active != pencodePanelOutput {
		t.Fatalf("Escape changed layout or tool: before=%+v after=%+v tool=%v", saved, m.dock, m.bottom.active)
	}
	start("editor-grip")
	move(side.X+side.Width/2, side.Y+side.Height/2)
	release()
	if bounds("editor-panel").X != side.X {
		t.Fatalf("swap: %+v", m.dock)
	}
	start("sidebar-grip")
	move(area.X+area.Width/2, area.Y+3)
	release()
	if tree := bounds("sidebar"); tree.Width < area.Width-1 || tree.Y != area.Y {
		t.Fatalf("tree: %v", tree)
	}
	tree := bounds("sidebar")
	h = bounds("sidebar-resize")
	start("sidebar-resize")
	state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: float64(h.X+3) * 1.25, Y: float64(h.Y+33) * 1.25})
	step()
	step()
	if got := bounds("sidebar"); math.Abs(float64(got.Height-tree.Height)-30) > 1 {
		t.Fatalf("horizontal resize %v -> %v", tree, got)
	}
	ed = bounds("editor-panel")
	start("status-debug")
	move(ed.X+ed.Width/2, ed.Y+30)
	release()
	tools = bounds("bottom-panel")
	ed = bounds("editor-panel")
	if m.bottom.active != pencodePanelDebug || tools.Y+tools.Height > ed.Y || tools.Width != ed.Width || tools.Y <= bounds("sidebar").Y {
		t.Fatalf("nested split: debug=%v editor=%v", tools, ed)
	}
	editorContextClick(t, app, m, state, "status-debug")
	if m.bottom.active != pencodePanelClosed || bounds("editor-panel").Height <= ed.Height {
		t.Fatal("closing the tool did not release space")
	}
	editorContextClick(t, app, m, state, "status-debug")
	if got := bounds("bottom-panel"); got != tools {
		t.Fatalf("lost tool position: %v -> %v", tools, got)
	}
	m.runShortcut(m.fontResources, pencodeShortcutSidebar)
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	if !m.sidebarHidden() || bounds("statusbar").Y != area.Y {
		t.Fatal("collapsing the tree left a gap")
	}
	m.runShortcut(m.fontResources, pencodeShortcutSidebar)
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	editorContextClick(t, app, m, state, "dock-reset")
	if m.docked() || bounds("sidebar").X != area.X {
		t.Fatal("reset failed")
	}
}

func TestDockDragFollowsPointer(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	m.setZoom(m.fontResources, 125)
	m.bottom.active = pencodePanelDebug
	m.sidebarWidthStyle = "width:302px;"
	m.bottom.heightStyle = "height:241px;max-height:75%;"
	markPencodeRootDirtyByModel(m.fontResources, m)
	step := func() { languageInteractionStep(t, app) }
	step()
	step()
	move := func(x, y float64) {
		state.Enqueue(input.Event{Kind: input.EventMouseMove, X: x * 1.25, Y: y * 1.25})
		step()
	}
	hidden := func() {
		t.Helper()
		n, _ := m.fontResources.HTMLNode(m.surface, "dock-drag")
		if _, ok := n.Bounds(); ok {
			t.Fatal("drag image left visible")
		}
	}
	dragFrame := func() htmlui.Rect {
		t.Helper()
		r := editorContextBounds(t, m, "dock-drag")
		r.X, r.Y = m.dock.drag.x, m.dock.drag.y
		if m.fontResources.HTMLSetOffset(m.surface, "dock-drag", r.X-1, r.Y-1) {
			t.Fatal("frame offset not applied")
		}
		return r
	}
	for _, item := range []struct{ handle, control string }{
		{"editor-grip", "editor"},
		{"sidebar-grip", "reload-from-disk"},
		{"statusbar-grip", "status-debug"},
		{"panel-grip", "panel-close"},
		{"status-debug", "panel-close"},
		{"status-output", ""},
	} {
		x, y := fileDragPoint(t, m, item.handle)
		original, _ := m.extensionAnchorBounds(m.fontResources, item.control)
		state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
		step()
		hidden()
		move(400, 200)
		frame := dragFrame()
		child, _ := m.extensionAnchorBounds(m.fontResources, item.control)
		if item.control != "" {
			if math.Abs(float64(child.Width-original.Width*m.dock.drag.scale)) > .1 || child.Width <= 0 || !languageRectContains(frame, child.X, child.Y) {
				t.Fatalf("%s not in lifted preview: original %v, scaled %v, frame %v, drag=%+v", item.handle, original, child, frame, m.dock.drag)
			}
		} else if frame.Height > 35 || m.bottom.active != pencodePanelDebug {
			t.Fatal("inactive panel was opened while dragging")
		}
		if n := testing.AllocsPerRun(50, func() { m.syncDockDrag(m.fontResources) }); n != 0 {
			t.Fatalf("%s: stationary preview allocated %g times", item.handle, n)
		}
		move(456, 233)
		next := dragFrame()
		if next.X-frame.X != 56 || next.Y-frame.Y != 33 {
			t.Fatalf("preview did not follow pointer: %v -> %v", frame, next)
		}
		if item.control != "" {
			current, _ := m.extensionAnchorBounds(m.fontResources, item.control)
			if math.Abs(float64(current.X-child.X)-56) > .1 || math.Abs(float64(current.Y-child.Y)-33) > .1 {
				t.Fatalf("%s stayed behind: %v -> %v", item.handle, child, current)
			}
		}
		move(5, 12)
		editorContextBounds(t, m, "dock-drag")
		fileDragRelease(t, app, state)
		hidden()
		if item.control != "" {
			current, _ := m.extensionAnchorBounds(m.fontResources, item.control)
			if current != original {
				t.Fatalf("%s did not return: %v -> %v", item.handle, original, current)
			}
		}
	}
}

func TestDockStatusBar(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	step := func() { languageInteractionStep(t, app) }
	bounds := func(id string) htmlui.Rect { t.Helper(); return editorContextBounds(t, m, id) }
	m.setZoom(m.fontResources, 125)
	m.changeLanguage("en")
	var calls int
	if err := m.session.Actions.Register(actions.Definition{
		Action: peb.Action{ID: "native/server", Text: "Web Server", Location: peb.StatusBar},
		Run:    func(peb.ActionContext) error { calls++; return nil },
	}); err != nil {
		t.Fatal(err)
	}
	markPencodeRootDirtyByModel(m.fontResources, m)
	step()
	step()
	original, area := bounds("statusbar"), bounds("workspace")
	drag := func(handle string, x, y float32) {
		t.Helper()
		px, py := fileDragPoint(t, m, handle)
		if handle == "statusbar" {
			px = float64(original.X+original.Width*.6) * 1.25
		}
		state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: px, Y: py})
		state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(x) * 1.25, Y: float64(y) * 1.25})
		step()
	}
	cx, cy := area.X+area.Width/2, area.Y+area.Height/2
	for _, drop := range []struct {
		handle string
		x, y   float32
		edge   dockEdge
	}{
		{"statusbar", area.X + 3, cy, dockLeft},
		{"statusbar-grip", cx, area.Y + 3, dockTop},
		{"statusbar-grip", area.X + area.Width - 3, cy, dockRight},
		{"statusbar-grip", cx, area.Y + area.Height - 3, dockBottom},
	} {
		if drop.edge == dockRight {
			m.changeLanguage("zh-CN")
			markPencodeRootDirtyByModel(m.fontResources, m)
			step()
		}
		drag(drop.handle, drop.x, drop.y)
		if m.dock.drag.source != dockStatus || !m.dock.drag.active {
			t.Fatalf("missing status drag: %+v", m.dock.drag)
		}
		preview := bounds("dock-preview")
		fileDragRelease(t, app, state)
		bar := bounds("statusbar")
		if m.dock.layout.toolEdge() != drop.edge || bar != preview || !languageRectContains(bar, drop.x, drop.y) {
			t.Fatalf("edge %v preview=%v bar=%v layout=%+v", drop.edge, preview, bar, m.dock.layout)
		}
		first, last, action := bounds("status-source-control"), bounds("status-debug"), bounds("action-native/server")
		if !drop.edge.vertical() {
			checkVerticalText(t, m, first, last)
		}
		if !languageRectContains(bar, action.X, action.Y) || !languageRectContains(bar, last.X, last.Y) || (first.Y == last.Y) != drop.edge.vertical() {
			t.Fatalf("edge %v bar=%v buttons=%v %v action=%v", drop.edge, bar, first, last, action)
		}
		if m.dockSource(m.fontResources, action.X+1, action.Y+1).source != dockNone {
			t.Fatal("extension action started a drag")
		}
		editorContextClick(t, app, m, state, "action-native/server")
		editorContextClick(t, app, m, state, "status-output")
		tools := bounds("bottom-panel")
		if m.bottom.active != pencodePanelOutput || bar != bounds("statusbar") {
			t.Fatalf("activation moved bar %v tools %v", bar, tools)
		}
		group := dockUnion(bar, tools)
		if drop.edge.vertical() {
			if bar.Height != 32 || tools.Width != bar.Width || math.Abs(float64(group.Height-tools.Height-38)) > .1 {
				t.Fatalf("split horizontal group %v %v", bar, tools)
			}
		} else {
			if bar.Width != 32 || tools.Height != bar.Height || math.Abs(float64(group.Width-tools.Width-38)) > .1 || last.Width >= last.Height {
				t.Fatalf("split vertical group %v %v button %v", bar, tools, last)
			}
		}
		if drop.edge == dockRight {
			bounds("status-details")
			if err := m.applyExtensionUI("codex", &extensions.ActionSession{}, peb.UI{ID: "chat", Title: "Chat", Kind: peb.EditorTab, View: &peb.EditorView{HTML: "<p>chat</p>"}}); err != nil {
				t.Fatal(err)
			}
			markPencodeRootDirtyByModel(m.fontResources, m)
			step()
			step()
			details, _ := m.fontResources.HTMLNode(m.surface, "status-details")
			action := bounds("action-native/server")
			if _, ok := details.Bounds(); ok || bar.Y+bar.Height-action.Y-action.Height > 8 {
				t.Fatalf("empty status details reserved space: bar=%v action=%v", bar, action)
			}
			m.selectEditorTab(m.tabLayout[0].tab)
			markPencodeRootDirtyByModel(m.fontResources, m)
			step()
			bounds("status-details")
			drag("statusbar-grip", area.X+3, cy)
			preview := bounds("dock-preview")
			if m.dock.drag.companion != dockTools {
				t.Fatal("drag left the active panel behind")
			}
			fileDragRelease(t, app, state)
			bar, tools = bounds("statusbar"), bounds("bottom-panel")
			got := dockUnion(bar, tools)
			if math.Abs(float64(preview.Width-got.Width)) > .1 || bar.X != area.X || tools.X != bar.X+38 || tools.Height != bar.Height {
				t.Fatalf("group preview=%v bar=%v tools=%v", preview, bar, tools)
			}
		}
		editorContextClick(t, app, m, state, "status-output")
		if m.bottom.active != pencodePanelClosed {
			t.Fatal("tool click failed")
		}
	}
	if calls != 4 {
		t.Fatalf("action clicks = %d", calls)
	}
	saved := m.dock.layout
	drag("statusbar-grip", area.X+3, cy)
	state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyEscape})
	state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyEscape})
	step()
	fileDragRelease(t, app, state)
	if m.dock.layout != saved || m.dock.preview != "" || m.dock.drag.active {
		t.Fatal("Escape did not cancel the status bar drag")
	}
	m.changeLanguage("en")
	editorContextClick(t, app, m, state, "dock-reset")
	if bounds("statusbar") != original {
		t.Fatalf("status bar did not reset: %v -> %v layout=%+v", original, bounds("statusbar"), m.dock.layout)
	}
}

func checkVerticalText(t *testing.T, m *workspaceModel, first, last htmlui.Rect) {
	t.Helper()
	var count int
	var top, bottom float32
	surface := m.fontResources.Ref[scene.UIGlobalTransform](m.surface).Matrix.Inv()
	for e, a := range m.fontResources.Query[scene.Text2D]() {
		v := a.Ref().Value.String()
		if v != "Source" && v != "Debug" && v != "调" && v != "试" {
			continue
		}
		tr := surface.Mul4(m.fontResources.Ref[scene.UIGlobalTransform](e).Matrix)
		if !languageRectContains(first, tr[12], tr[13]) && !languageRectContains(last, tr[12], tr[13]) {
			continue
		}
		switch v {
		case "Source", "Debug":
			if tr[1] < .99 {
				t.Fatalf("horizontal word %s", v)
			}
		case "调":
			top = tr[13]
		case "试":
			bottom = tr[13]
		}
		count++
	}
	if count != 2 || m.locale.ID == "zh-CN" && bottom <= top {
		t.Fatalf("vertical labels %s: matched %d, y %v..%v", m.locale.ID, count, top, bottom)
	}
}

func TestDockFileStatus(t *testing.T) {
	app, m, _, _ := languageInteractionFixture(t)
	world := m.fontResources
	m.changeLanguage("en")
	m.setZoom(world, 110)
	m.dock.layout = m.currentDock(world, editorContextBounds(t, m, "workspace")).move(dockTools, dockNone, dockRight)
	markPencodeRootDirtyByModel(world, m)
	step := func() {
		languageInteractionStep(t, app)
		languageInteractionStep(t, app)
	}
	step()
	width := checkEditorStatus(t, m).Width
	const row = "abcdefghijklmnopqrstuvwxyz123\n"
	content := strings.Repeat(row, 1131) + "end"
	m.updateActiveContent(content)
	m.setEditorValueAndCaret(world, content, 142*len(row)+23)
	app.RequestRender()
	step()
	if checkEditorStatus(t, m).Width <= width {
		t.Fatalf("status did not grow for %q", m.editor.caretInfo)
	}
	m.dock.layout = dockLayout{}
	markPencodeRootDirtyByModel(world, m)
	step()
	wide := checkEditorStatus(t, m)
	if editorContextBounds(t, m, "caret-info").Y != editorContextBounds(t, m, "line-info").Y {
		t.Fatal("status wrapped with room for both labels")
	}
	details, _ := world.HTMLNode(m.surface, "status-details")
	details.SetAttribute("style", "max-width: 180px")
	app.RequestRender()
	step()
	narrow := checkEditorStatus(t, m)
	if narrow.Height <= wide.Height {
		t.Fatalf("status did not wrap: wide=%v narrow=%v", wide, narrow)
	}
	// Check painted words because the label bounds can also fit an ellipsis.
	missing := make(map[string]bool)
	for word := range strings.FieldsSeq(m.editor.caretInfo + " " + m.lineInfo) {
		missing[word] = true
	}
	surface := world.Ref[scene.UIGlobalTransform](m.surface).Matrix.Inv()
	for e, a := range world.Query[scene.Text2D]() {
		tr := surface.Mul4(world.Ref[scene.UIGlobalTransform](e).Matrix)
		if languageRectContains(narrow, tr[12], tr[13]) {
			delete(missing, a.Ref().Value.String())
		}
	}
	if len(missing) != 0 {
		t.Fatalf("missing status text %v in %v", missing, narrow)
	}
}

func checkEditorStatus(t *testing.T, m *workspaceModel) htmlui.Rect {
	t.Helper()
	editor := editorContextBounds(t, m, "editor")
	details := editorContextBounds(t, m, "status-details")
	right := editor.X + editor.Width - details.X - details.Width
	bottom := editor.Y + editor.Height - details.Y - details.Height
	if details.X < editor.X || right < 8 || right > 20 || bottom < 4 || bottom > 16 {
		t.Fatalf("status %v outside bottom right of editor %v", details, editor)
	}
	caret := editorContextBounds(t, m, "caret-info")
	lines := editorContextBounds(t, m, "line-info")
	if caret.X+caret.Width > lines.X && caret.Y+caret.Height > lines.Y ||
		min(caret.X, lines.X) < details.X || max(caret.X+caret.Width, lines.X+lines.Width) > details.X+details.Width {
		t.Fatalf("status labels overlap or overflow: caret=%v lines=%v details=%v", caret, lines, details)
	}
	return details
}
