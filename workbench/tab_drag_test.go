package workbench

import (
	"fmt"
	"slices"
	"testing"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

func TestEditorTabDragMixedOrder(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	p, path := m.activeProjectState(), m.activePath
	m.setZoom(m.fontResources, 125)
	m.updateActiveContent("unsaved\n")
	diff := &sourceTab{Key: "changes::main.go", Kind: "changes", Path: "main.go"}
	p.sourceControl.Tabs = []*sourceTab{diff}
	if err := m.applyExtensionUI("codex", &extensions.ActionSession{}, peb.UI{ID: "chat", Title: "修复特权卡材料生产延迟", Kind: peb.EditorTab, View: &peb.EditorView{HTML: "<p>chat</p>"}}); err != nil {
		t.Fatal(err)
	}
	chat := m.actions.ui.editor
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	fileID, diffID := fileTabID(p, path), "sc-tab-group:"+diff.Key
	file, extension, comparison := pencodeEditorTab{project: p, path: path}, pencodeEditorTab{surface: chat}, pencodeEditorTab{project: p, source: diff}
	queue := func(kind input.EventKind, id string, fraction float32) {
		t.Helper()
		r := editorContextBounds(t, m, id)
		zoom := float64(m.settings.Zoom) / 100
		state.Enqueue(input.Event{Kind: kind, Button: input.MouseLeft, X: float64(r.X+r.Width*fraction) * zoom, Y: float64(r.Y+r.Height/2) * zoom})
	}
	check := func(want ...pencodeEditorTab) {
		t.Helper()
		if got := slices.Collect(m.editorTabs()); !slices.Equal(got, want) || m.actions.ui.editor != chat || !p.Files[path].Dirty {
			t.Fatalf("drag changed selection or edits, or got order %v, want %v", got, want)
		}
	}
	queue(input.EventMouseDown, fileID, .25)
	queue(input.EventMouseMove, "active-tab", .9)
	languageInteractionStep(t, app)
	check(file, extension, comparison)
	placeholder, _ := m.fontResources.HTMLNode(m.surface, fileID)
	if _, ok := placeholder.Attribute("data-placeholder"); !ok || editorContextBounds(t, m, fileID).X <= editorContextBounds(t, m, "active-tab").X {
		t.Fatal("missing placeholder after chat")
	}
	editorContextBounds(t, m, "editor-tab-preview")
	local, _ := m.fontResources.Resource[*input.State]()
	if n := testing.AllocsPerRun(100, func() { m.updateEditorTabDrag(m.fontResources, local) }); n != 0 {
		t.Fatalf("dragging allocated %g times", n)
	}
	fileDragRelease(t, app, state)
	check(extension, file, comparison)
	if _, ok := placeholder.Attribute("data-placeholder"); ok {
		t.Fatal("placeholder remained after release")
	}
	queue(input.EventMouseDown, diffID, .25)
	queue(input.EventMouseUp, "active-tab", .1)
	languageInteractionStep(t, app)
	check(comparison, extension, file)
	queue(input.EventMouseDown, "active-tab", .25)
	queue(input.EventMouseUp, fileID, .9)
	languageInteractionStep(t, app)
	check(comparison, file, extension)
	m.runShortcut(m.fontResources, pencodeShortcutPrevious)
	if m.activeFile() != p.Files[path] || m.actions.ui.editor != nil || m.activeContent() != "unsaved\n" {
		t.Fatal("previous did not reach the edited file")
	}
	m.closeEditorTabs(pencodeCloseRightTabs, file)
	if got := slices.Collect(m.editorTabs()); !slices.Equal(got, []pencodeEditorTab{comparison, file}) {
		t.Fatalf("close right ignored new order: %v", got)
	}
}

func TestEditorTabDragScrolledAndCancelled(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	p := m.activeProjectState()
	for i := range 20 {
		name := fmt.Sprintf("document-%02d.txt", i)
		p.Files[name] = &openFile{Path: name, Name: name}
		p.Tabs = appendFileTab(p.Tabs, p.Files[name])
	}
	m.selectProjectTab(p, "document-19.txt")
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	original := slices.Clone(p.Tabs)
	scroll := m.fontResources.Ref[scene.UIScroll](m.tabScroll.area)
	before := scroll.Position.X()
	r := editorContextBounds(t, m, "active-tab")
	strip := editorContextBounds(t, m, "tabs")
	x, y := float64(r.X+before+15), float64(r.Y+r.Height/2)
	queue := func(kind input.EventKind, x, y float64) {
		state.Enqueue(input.Event{Kind: kind, Button: input.MouseLeft, X: x, Y: y})
	}
	queue(input.EventMouseDown, x, y)
	queue(input.EventMouseMove, float64(strip.X+3), y)
	languageInteractionStep(t, app)
	if before >= 0 || m.fontResources.Ref[scene.UIScroll](m.tabScroll.area).Position.X() <= before || !m.editorTabDrag.active {
		t.Fatal("drag did not scroll towards the left edge")
	}
	state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyEscape})
	state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyEscape})
	languageInteractionStep(t, app)
	fileDragRelease(t, app, state)
	if m.editorTabDrag.active || !slices.Equal(p.Tabs, original) {
		t.Fatal("Escape did not cancel the move")
	}
	offset := m.fontResources.Ref[scene.UIScroll](m.tabScroll.area).Position.X()
	closeX, closeY := fileDragPoint(t, m, "file-tab-close:"+p.Path+":document-18.txt")
	queue(input.EventMouseDown, closeX+float64(offset), closeY)
	queue(input.EventMouseMove, x, y)
	languageInteractionStep(t, app)
	if m.editorTabDrag.active {
		t.Fatal("close button started a drag")
	}
	fileDragRelease(t, app, state)
	queue(input.EventMouseDown, x+float64(offset-before), y)
	target := editorContextBounds(t, m, fileTabID(p, "document-17.txt"))
	queue(input.EventMouseUp, float64(target.X+offset+5), y)
	languageInteractionStep(t, app)
	want := []string{"document-19.txt", "document-17.txt", "document-18.txt"}
	if !slices.Equal(p.Tabs[len(p.Tabs)-3:], want) || p.ActivePath != "document-19.txt" {
		t.Fatalf("scrolled reorder failed: %v", p.Tabs)
	}
}
