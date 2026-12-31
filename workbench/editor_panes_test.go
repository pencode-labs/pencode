package workbench

import (
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

func TestEditorPaneDrag(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	step := func() { languageInteractionStep(t, app) }
	bounds := func(ref string) htmlui.Rect { t.Helper(); return editorContextBounds(t, m, ref) }
	m.setZoom(m.fontResources, 125)
	p := m.activeProjectState()
	path := m.activePath
	saved := func() []editorPaneState {
		t.Helper()
		data, err := os.ReadFile(m.session.projectStateFile(p.historyKey))
		if err != nil {
			t.Fatal(err)
		}
		var saved pencodeProjectState
		if err := json.Unmarshal(data, &saved); err != nil {
			t.Fatal(err)
		}
		return saved.EditorPanes
	}
	m.updateActiveContent("one unsaved\n")
	openChat := func(title string) *pencodeExtensionSurface {
		t.Helper()
		if err := m.applyExtensionUI("codex", &extensions.ActionSession{}, peb.UI{ID: "chat", Title: title, Kind: peb.EditorTab, View: &peb.EditorView{HTML: `<textarea data-ref="message"></textarea>`}}); err != nil {
			t.Fatal(err)
		}
		markPencodeRootDirtyByModel(m.fontResources, m)
		step()
		step()
		return m.actions.ui.editor
	}
	chat := openChat("Chat")
	drag := func(id string, x, y float32) {
		t.Helper()
		px, py := fileDragPoint(t, m, id)
		state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: px, Y: py})
		state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(x) * 1.25, Y: float64(y) * 1.25})
		step()
		if !m.editorTabDrag.active {
			t.Fatalf("drag not active %s", id)
		}
		bounds("editor-tab-preview")
		bounds("dock-preview")
		fileDragRelease(t, app, state)
	}
	r := bounds("editor-panel")
	drag(m.tabLayout[1].selectID, r.X+r.Width-8, r.Y+r.Height/2)
	if panes := saved(); len(panes) != 1 || panes[0].Owner != "codex" || panes[0].ID != "chat" || panes[0].Edge != dockRight || panes[0].Share != 5000 {
		t.Fatalf("drop was not saved: %+v", panes)
	}
	code, ext := bounds("editor"), bounds(chat.rootID)
	if code.Height < r.Height-100 || !chat.live() || code.X+code.Width > ext.X+1 || ext.Width < 200 || m.activeContent() != "one unsaved\n" {
		t.Fatalf("split chat=%v editor=%v", ext, code)
	}
	editorContextClick(t, app, m, state, chat.focus[0].id)
	state.Enqueue(input.Event{Kind: input.EventTextInput, Text: "draft"})
	step()
	inputField, ok := m.fontResources.HTMLControl(m.surface, chat.focus[0].id)
	if !ok || m.fontResources.Ref[engineui.TextField](inputField).Text().String() != "draft" || m.activeContent() != "one unsaved\n" {
		t.Fatal("split chat did not accept input independently")
	}
	rail := bounds(m.editorGroups().panes[0].rail)
	x, y := float64(rail.X+2)*1.25, float64(rail.Y+rail.Height/2)*1.25
	state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
	state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x - 50, Y: y})
	step()
	step()
	if w := bounds(chat.rootID).Width; w < ext.Width+39 || w > ext.Width+41 {
		t.Fatalf("resize %v -> %v", ext, bounds(chat.rootID))
	}
	if panes := saved(); len(panes) != 1 || panes[0].Share <= 5000 || panes[0].Share != m.editorGroups().panes[0].Share {
		t.Fatalf("divider change was not saved: %+v", panes)
	}
	resized := bounds(chat.rootID)
	editorContextClick(t, app, m, state, "file-tab-close:"+chat.rootID)
	step()
	if len(m.tabLayout) != 1 || bounds("editor").Width <= code.Width {
		t.Fatal("closing chat did not release its space")
	}
	m.saveProjectState(p)
	if panes := saved(); len(panes) != 1 || panes[0].Share <= 5000 || panes[0].Edge != dockRight {
		t.Fatalf("closed chat lost its saved split: %+v", panes)
	}
	chat = openChat("New chat")
	if got := bounds(chat.rootID); got != resized {
		t.Fatalf("reopened chat bounds = %v, want %v", got, resized)
	}
	strip := bounds("tabs")
	drag(m.tabLayout[1].selectID, strip.X+15, strip.Y+15)
	if m.editorGroups() != nil || m.actions.ui.editor != chat || len(saved()) != 0 {
		t.Fatal("chat did not rejoin")
	}
	drag(m.tabLayout[0].selectID, r.X+8, r.Y+r.Height/2)
	group := m.editorGroups().panes[0]
	if !chat.live() || !group.seen || group.File != path {
		t.Fatal("file did not detach")
	}
	c, ok := m.fontResources.HTMLControl(m.surface, group.code)
	if !ok || m.fontResources.Ref[engineui.TextField](c).Text() != p.Files[path].snapshot() {
		t.Fatal("split lost editor contents")
	}
	editorContextClick(t, app, m, state, group.code)
	if m.activeFile() != p.Files[path] || !chat.live() {
		t.Fatal("could not activate detached code")
	}
	code, ext = bounds("editor"), bounds(chat.rootID)
	if code.X+code.Width > ext.X+1 || ext.Width < 200 {
		t.Fatalf("split chat=%v editor=%v", ext, code)
	}
	diff := &sourceTab{Key: "changes::main.go", Kind: "changes", Path: path}
	p.sourceControl.Tabs = []*sourceTab{diff}
	markPencodeRootDirtyByModel(m.fontResources, m)
	step()
	step()
	drag("sc-tab:"+diff.Key, ext.X+ext.Width/2, ext.Y+ext.Height-4)
	third := bounds(m.editorGroups().panes[1].ref)
	if third.Y < bounds(chat.rootID).Y+bounds(chat.rootID).Height-1 || third.X < code.X+code.Width-1 {
		t.Fatalf("overlap %v %v %v", third, bounds(chat.rootID), code)
	}
	editorContextClick(t, app, m, state, "sc-tab:"+diff.Key)
	step()
	if !chat.live() || bounds("source-content").Y < third.Y {
		t.Fatal("diff did not take focus in its own group")
	}
	editorContextClick(t, app, m, state, "sc-close-tab:"+diff.Key)
	step()
	if len(m.editorGroups().panes) != 1 || bounds(chat.rootID).Height != ext.Height {
		t.Fatal("closing comparison did not release its space")
	}
}

func TestEditorPaneFileFocusAndClose(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	step := func() { languageInteractionStep(t, app) }
	p := m.activeProjectState()
	main := p.ActivePath
	for _, name := range []string{"left.txt", "right.txt"} {
		p.Files[name] = &openFile{Path: name, Name: name}
		p.Tabs = appendFileTab(p.Tabs, p.Files[name])
	}
	markPencodeRootDirtyByModel(m.fontResources, m)
	step()
	step()
	r := editorContextBounds(t, m, "editor-panel")
	for i, x := range []float32{r.X + 4, r.X + r.Width - 4} {
		px, py := fileDragPoint(t, m, m.tabLayout[i+1].selectID)
		z := float64(m.settings.Zoom) / 100
		state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: px, Y: py})
		state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(x) * z, Y: float64(r.Y+r.Height/2) * z})
		step()
		fileDragRelease(t, app, state)
	}
	g := m.editorGroups()
	if g == nil || len(g.panes) != 2 || g.main.File != main {
		t.Fatal("two files did not detach")
	}
	write := func(ref, value string) {
		t.Helper()
		editorContextClick(t, app, m, state, ref)
		step()
		state.Enqueue(input.Event{Kind: input.EventTextInput, Text: value})
		step()
		step()
		if m.activeContent() != value {
			t.Fatalf("input %q in %q: got %q", value, m.activePath, m.activeContent())
		}
	}
	write(g.panes[0].code, "left")
	write(g.panes[1].code, "right")
	if p.Files["left.txt"].content() != "left" {
		t.Fatal("switching panes lost the previous edit")
	}
	m.closeProjectTab(p, main)
	markPencodeRootDirtyByModel(m.fontResources, m)
	step()
	step()
	if m.editorGroups() != g || len(g.panes) != 1 || g.main.File != "right.txt" || g.main.box.pct.Width != g.panes[0].box.pct.Width {
		t.Fatalf("closing the strip lost the remaining split: %+v", g)
	}
	editorContextClick(t, app, m, state, "dock-reset")
	step()
	if m.editorGroups() != nil || len(p.Tabs) != 2 || editorContextBounds(t, m, "editor-panel").Width != r.Width {
		t.Fatal("reset did not merge the remaining tabs")
	}
}

func TestEditorPaneDelayedExtensionRestore(t *testing.T) {
	app, m, _, _ := languageInteractionFixture(t)
	p := m.activeProjectState()
	p.Files["next.txt"] = &openFile{Path: "next.txt", Name: "next.txt"}
	p.Tabs = appendFileTab(p.Tabs, p.Files["next.txt"])
	saved := &pencodeProjectState{
		EditorMain: &editorPaneID{Owner: "codex", ID: "composer"},
		EditorPanes: []editorPaneState{
			{editorPaneID: editorPaneID{File: p.ActivePath}, Edge: dockLeft, Share: 4000, Target: dockEditor},
			{editorPaneID: editorPaneID{File: "next.txt"}, Edge: dockBottom, Share: 3500, Target: dockEditor},
		},
	}
	m.applyProjectState(p, saved)
	refresh := func() {
		markPencodeRootDirtyByModel(m.fontResources, m)
		languageInteractionStep(t, app)
		languageInteractionStep(t, app)
	}
	refresh()
	refresh()
	g := m.editorGroups()
	if g == nil || len(g.panes) != 2 || g.main.tab.path != "next.txt" || g.main.box.pct.Height != 100 || g.main.editorPaneID != *saved.EditorMain {
		t.Fatal("pending extension displaced a file or lost its saved position")
	}
	if err := m.applyExtensionUI("codex", &extensions.ActionSession{}, peb.UI{ID: "composer", Title: "Chat", Kind: peb.EditorTab, View: &peb.EditorView{HTML: "<p>Chat</p>"}}); err != nil {
		t.Fatal(err)
	}
	refresh()
	if g.main.tab.surface != m.actions.ui.editor || g.main.box.pct.Height != 65 || math.Abs(float64(g.main.box.pct.Width-g.panes[0].box.pct.Width*1.5)) > .001 || !g.panes[1].seen || g.panes[1].box.pct.Y != 65 {
		t.Fatalf("returning extension lost the split: %+v", g.main)
	}
	editorContextBounds(t, m, g.panes[1].code)
	editorContextBounds(t, m, m.actions.ui.editor.rootID)
}

func TestEditorPaneExtensionAlone(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	p := m.activeProjectState()
	split := editorPaneState{editorPaneID: editorPaneID{Owner: "codex", ID: "composer"}, Edge: dockBottom, Target: dockEditor, Share: 3500}
	m.applyProjectState(p, &pencodeProjectState{EditorMain: &editorPaneID{File: p.ActivePath}, EditorPanes: []editorPaneState{split}})
	refresh := func() {
		markPencodeRootDirtyByModel(m.fontResources, m)
		languageInteractionStep(t, app)
		languageInteractionStep(t, app)
	}
	open := func() *pencodeExtensionSurface {
		t.Helper()
		if err := m.applyExtensionUI("codex", &extensions.ActionSession{}, peb.UI{ID: "composer", Title: "Chat", Kind: peb.EditorTab, View: &peb.EditorView{HTML: "<p>Chat</p>"}}); err != nil {
			t.Fatal(err)
		}
		refresh()
		return m.actions.ui.editor
	}
	chat := open()
	bottom := editorContextBounds(t, m, chat.rootID)
	m.closeProjectTab(p, p.ActivePath)
	refresh()
	full := editorContextBounds(t, m, chat.rootID)
	if full.Height <= bottom.Height {
		t.Fatal("only tab did not fill the editor")
	}
	editorContextClick(t, app, m, state, "file-tab-close:"+chat.rootID)
	refresh()
	chat = open()
	if got := editorContextBounds(t, m, chat.rootID); got != full {
		t.Fatalf("reopening chat left an empty split: got %v, want %v", got, full)
	}
	p.Files["next.txt"] = &openFile{Path: "next.txt", Name: "next.txt"}
	p.Tabs = appendFileTab(p.Tabs, p.Files["next.txt"])
	m.selectProjectTab(p, "next.txt")
	refresh()
	if got := editorContextBounds(t, m, chat.rootID); got != bottom {
		t.Fatalf("opening a file did not restore the bottom split: got %v, want %v", got, bottom)
	}
}

func TestEditorPaneWorkspaceDock(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	step := func() { languageInteractionStep(t, app) }
	bounds := func(ref string) htmlui.Rect { t.Helper(); return editorContextBounds(t, m, ref) }
	project := m.activeProjectState()
	for _, name := range []string{"bottom.txt", "right.txt"} {
		project.Files[name] = &openFile{Path: name, Name: name}
		project.Tabs = appendFileTab(project.Tabs, project.Files[name])
	}
	m.setZoom(m.fontResources, 125)
	m.bottom.active = pencodePanelOutput
	markPencodeRootDirtyByModel(m.fontResources, m)
	step()
	step()
	area := bounds("workspace")
	drag := func(index int, x, y float32) {
		t.Helper()
		ref := m.tabLayout[index].selectID
		if pane := m.tabLayout[index].pane; pane != nil {
			ref = pane.grip
		}
		px, py := fileDragPoint(t, m, ref)
		state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: px, Y: py})
		state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(x) * 1.25, Y: float64(y) * 1.25})
		step()
		preview := bounds("dock-preview")
		if n := testing.AllocsPerRun(50, func() { m.updateEditorTabDrag(m.fontResources, state) }); n != 0 {
			t.Fatalf("stationary tab drag allocated %g times", n)
		}
		fileDragRelease(t, app, state)
		g := m.editorGroups()
		box := bounds(g.byID[m.tabLayout[index].tab.paneID()].ref)
		if math.Abs(float64(box.X-preview.X))+math.Abs(float64(box.Y-preview.Y))+math.Abs(float64(box.Width-preview.Width))+math.Abs(float64(box.Height-preview.Height)) > .2 {
			t.Fatalf("preview %v does not match docked pane %v", preview, box)
		}
	}
	ed := bounds("editor-panel")
	drag(1, ed.X+ed.Width/2, ed.Y+ed.Height-4)
	drag(2, area.X+area.Width-4, area.Y+area.Height/2)
	g := m.editorGroups()
	right := g.panes[1]
	box := bounds(right.ref)
	if right.Target != dockNone || box.Height != area.Height || box.Y != area.Y || box.X+box.Width != area.X+area.Width {
		t.Fatalf("right pane does not span workspace: %v in %v", box, area)
	}
	for _, ref := range []string{"sidebar", "bottom-panel", "statusbar", g.main.ref, g.panes[0].ref} {
		if r := bounds(ref); r.X+r.Width > box.X-dockGap+.1 {
			t.Fatalf("%s %v overlaps %v", ref, r, box)
		}
	}
	editorContextClick(t, app, m, state, "status-output")
	step()
	if bounds(right.ref) != box {
		t.Fatal("closing tools moved the independent pane")
	}
	drag(2, area.X+3, area.Y+area.Height/2)
	if left, tree := bounds(g.panes[1].ref), bounds("sidebar"); left.X != area.X || left.Height != area.Height || left.X+left.Width+dockGap > tree.X+.1 {
		t.Fatalf("left pane %v should sit outside tree %v", left, tree)
	}
	drag(2, area.X+area.Width/2, area.Y+area.Height-3)
	if bottom := bounds(g.panes[1].ref); bottom.X != area.X || bottom.Width != area.Width {
		t.Fatalf("bottom pane does not span workspace: %v", bottom)
	}
	strip := bounds("tabs")
	drag(2, strip.X+strip.Width/2, area.Y+3)
	if top := bounds(g.panes[1].ref); top.Y != area.Y || top.Width != area.Width {
		t.Fatalf("top pane does not span workspace: %v", top)
	}
}

func TestEditorPaneHighlightAndRejoin(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	world, project, main := m.fontResources, m.activeProjectState(), m.activeFile()
	const code = "// 示例\nexport const count: number = 42;\n"
	file := &openFile{Path: "runtime.ts", Name: "runtime.ts", contentSnapshot: snapshotText(code)}
	project.Files[file.Path] = file
	project.Tabs = appendFileTab(project.Tabs, file)
	m.setZoom(world, 125)
	step := func() { languageInteractionStep(t, app) }
	refresh := func() {
		markPencodeRootDirtyByModel(world, m)
		step()
		step()
	}
	refresh()
	drag := func(ref string, x, y float32) htmlui.Rect {
		t.Helper()
		px, py := fileDragPoint(t, m, ref)
		state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: px, Y: py})
		state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(x) * 1.25, Y: float64(y) * 1.25})
		step()
		preview := editorContextBounds(t, m, "dock-preview")
		fileDragRelease(t, app, state)
		return preview
	}
	r := editorContextBounds(t, m, "editor-panel")
	drag(m.tabLayout[1].selectID, r.X+r.Width/2, r.Y+r.Height-4)
	g := m.editorGroups()
	if g == nil || len(g.panes) != 1 || m.activeFile() != main {
		t.Fatal("dragging an inactive file should leave the main editor focused")
	}
	check := func(p *editorPane, f *openFile, comment int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for m.paneHighlight.pending != nil {
			if time.Now().After(deadline) {
				t.Fatal("pane highlighting did not finish")
			}
			time.Sleep(time.Millisecond)
			step()
		}
		step()
		ctrl, _ := world.HTMLControl(m.surface, p.code)
		id, _ := world.FindPart[engineui.ValuePart, scene.Text2D](ctrl)
		text, ok := world.Get[scene.Text2D](id)
		live, _ := world.Get[scene.Text2D](m.editor.text)
		if !ok || text.Value != f.snapshot() || text.Font != live.Font || text.FontSize != live.FontSize || text.TabWidth != live.TabWidth {
			t.Fatalf("pane lost its text or code style: font %p/%p size %v/%v tab %v/%v", text.Font, live.Font, text.FontSize, live.FontSize, text.TabWidth, live.TabWidth)
		}
		want := pencodeSyntaxColor(m.syntaxTheme.Resolve("comment").Foreground)
		if got := pencodeTestColour(text.Spans, comment); got != want {
			t.Fatalf("%s comment got %v, want %v (%d spans)", f.Path, got, want, len(text.Spans))
		}
		if n := testing.AllocsPerRun(50, func() { m.syncEditorPanes(world) }); n != 0 {
			t.Fatalf("unchanged editor panes allocated %g times", n)
		}
	}
	check(g.panes[0], file, 0)
	m.settings.FontSize++
	m.selectTheme("light-plus")
	refresh()
	settlePencodeHighlight(t, m)
	check(g.panes[0], file, 0)
	editorContextClick(t, app, m, state, g.panes[0].code)
	step()
	check(&g.main, main, len("package demo\n"))
	const edit = "export const a = 1;\n"
	m.updateActiveContent(edit + code)
	m.selectProjectTab(project, main.Path)
	refresh()
	check(g.panes[0], file, len(edit))
	target := editorContextBounds(t, m, g.main.ref)
	preview := drag(m.tabLayout[1].selectID, target.X+target.Width/2, target.Y+target.Height/2)
	if m.editorGroups() != nil || m.activeFile() != file || !file.Dirty || m.activeContent() != edit+code || len(project.Tabs) != 2 {
		t.Fatal("dropping on the main editor did not restore the edited tab")
	}
	if math.Abs(float64(preview.Height-r.Height)) > .2 || math.Abs(float64(preview.Width-r.Width)) > .2 {
		t.Fatalf("merge preview %v does not cover editor %v", preview, r)
	}
	drag(m.tabLayout[1].selectID, r.X+r.Width-4, r.Y+r.Height/2)
	g = m.editorGroups()
	if g == nil || len(g.panes) != 1 || m.activeFile() != file {
		t.Fatal("the active file did not detach again")
	}
	strip := editorContextBounds(t, m, "tabs")
	drag(g.panes[0].grip, strip.X+strip.Width/2, strip.Y+strip.Height/2)
	if m.editorGroups() != nil || m.activeFile() != file || m.activeContent() != edit+code {
		t.Fatal("dragging the grip back to the tab strip lost the active document")
	}
}
