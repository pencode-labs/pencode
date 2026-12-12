package workbench

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	"github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/protocol"
)

func settleFolderSearch(t *testing.T, m *workspaceModel) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for m.folderSearch.busy || m.folderSearch.details.ready != nil {
		m.pollFolderSearch()
		if time.Now().After(deadline) {
			t.Fatal("folder search timed out")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestFolderSearchReplaceBuffersDiskAndConflicts(t *testing.T) {
	m, p, _, _ := delayedFileModel(t)
	t.Cleanup(m.closeFolderSearchWorker)
	resourceTestWrite(t, p, "src/open.txt", "disk old")
	resourceTestWrite(t, p, "src/closed.txt", "中🙂 OLD old")
	resourceTestWrite(t, p, "outside.txt", "old")
	openProjectFile(p, "src/open.txt")
	m.syncActiveProjectFields()
	m.updateActiveContent("unsaved old old")
	m.openFolderSearch(p, "src", true)
	m.folderSearch.query, m.folderSearch.replacement = "old", "new"
	m.startFolderSearch()
	settleFolderSearch(t, m)
	if m.folderSearch.count != 4 {
		t.Fatalf("rows=%v, message=%s", m.folderSearch.rows, m.folderSearch.message)
	}
	m.replaceFolderSearch(false)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	settleFolderSearch(t, m)
	if m.folderSearch.count != 3 {
		t.Fatal("single replace changed wrong number of matches", m.folderSearch.message)
	}
	m.replaceFolderSearch(true)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	settleFolderSearch(t, m)
	if m.folderSearch.count != 0 || p.Files["src/open.txt"].content() != "unsaved new new" {
		t.Fatal("replace all failed")
	}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(p.Path, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if read("src/closed.txt") != "中🙂 new new" || read("src/open.txt") != "disk old" || read("outside.txt") != "old" {
		t.Fatal("disk/buffer scope was not preserved")
	}
	// Replacing an open buffer is undoable and remains dirty.
	m.undoActiveContent(nil)
	if m.activeContent() != "unsaved old old" || !m.activeFile().Dirty {
		t.Fatal("open buffer lost undo", m.activeContent())
	}
	m.folderSearch.query = "new"
	m.startFolderSearch()
	settleFolderSearch(t, m)
	resourceTestWrite(t, p, "src/closed.txt", "external new")
	m.folderSearch.replacement = "bad"
	m.replaceFolderSearch(true)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	if read("src/closed.txt") != "external new" || !strings.Contains(p.Status, "失败") {
		t.Fatal("stale result overwrote external edit", p.Status)
	}
}

func TestFolderReplaceReturnsToInitiatingProject(t *testing.T) {
	m, target, _, _ := delayedFileModel(t)
	t.Cleanup(m.closeProjectWorkers)
	resourceTestWrite(t, target, "match.txt", "before")
	owner := &pencodeProject{Path: t.TempDir()}
	m.projects = append(m.projects, owner)
	m.activateProject(owner)
	m.openFolderSearch(target, "", true)
	m.folderSearch.query, m.folderSearch.replacement = "before", "after"
	m.startFolderSearch()
	settleFolderSearch(t, m)
	m.replaceFolderSearch(true)

	m.activateProject(target)
	m.openFolderSearch(target, "", false)
	message := m.folderSearch.message
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	if m.folderSearch.message != message || target.Status != "" {
		t.Fatal("background replacement changed the foreground search or status")
	}
	m.activateProject(owner)
	settleFolderSearch(t, m)
	if m.folderSearch.replacing || m.folderSearch.count != 0 || !strings.Contains(owner.Status, "1") {
		t.Fatalf("replacement did not update the initiating search: %q, %d matches", owner.Status, m.folderSearch.count)
	}
}

func TestFolderSearchUpdatesKeepProjectTreeStable(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	world := m.fontResources
	m.updateActiveContent("needle needle\n")
	m.openFolderSearch(m.activeProjectState(), "", false)
	markPencodeRootDirtyByModel(world, m)
	for range 4 {
		languageInteractionStep(t, app)
	}
	if !pencodeControlFocused(world, m.surface, "folder-search-query") {
		t.Fatal("search input did not receive focus")
	}
	treeRevision, _ := app.World.ComponentRevision[html.Component[projectProps, struct{}]]()
	if treeRevision == 0 {
		t.Fatal("project tree was not mounted")
	}
	step := func() {
		languageInteractionStep(t, app)
		if revision, _ := app.World.ComponentRevision[html.Component[projectProps, struct{}]](); revision != treeRevision {
			t.Fatalf("folder search refreshed the project tree: revision %d -> %d", treeRevision, revision)
		}
	}
	for _, char := range "needle" {
		state.Enqueue(input.Event{Kind: input.EventTextInput, Text: string(char)})
		step()
	}
	if m.folderSearch.query != "needle" {
		t.Fatalf("query = %q, want needle", m.folderSearch.query)
	}
	deadline := time.Now().Add(10 * time.Second)
	for m.folderSearch.busy || !m.folderSearch.preview.ready {
		if time.Now().After(deadline) {
			t.Fatal("folder search preview timed out", m.folderSearch.message)
		}
		step()
		time.Sleep(time.Millisecond)
	}
	if m.folderSearch.count != 2 {
		t.Fatal(m.folderSearch.message)
	}
	if _, ok := world.HTMLNode(m.surface, "folder-search-result-1"); !ok {
		t.Fatal("search results were not rendered")
	}
}

func TestFolderSearchDirectoryInput(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	project, world := m.activeProjectState(), m.fontResources
	resourceTestWrite(t, project, "src/alpha/a.txt", "needle")
	resourceTestWrite(t, project, "src/archive/b.txt", "needle")
	resourceTestWrite(t, project, "src/apple.MD", "needle")
	m.startProjectScan(project, treeScanDisk)
	step := func() { languageInteractionStep(t, app) }
	waitPencodeProjectScan(t, project, step)
	m.openFolderSearch(project, "src", false)
	m.folderSearch.query = "needle"
	m.startFolderSearch()
	markPencodeRootDirtyByModel(world, m)
	step()
	settleFolderSearch(t, m)
	if m.folderSearch.count != 3 {
		t.Fatal(m.folderSearch.message)
	}
	entity, ok := world.HTMLControl(m.surface, folderSearchScopeRef)
	if !ok || world.Mut[engineui.TextField](entity).Value != "src" {
		t.Fatal("directory input did not show the initial scope")
	}
	typeDirectory := func(value string) {
		editorContextClick(t, app, m, state, folderSearchScopeRef)
		field := world.Mut[engineui.TextField](entity)
		field.Anchor, field.Caret = 0, len(field.Value)
		state.Enqueue(input.Event{Kind: input.EventTextInput, Text: value})
		step()
	}
	key := func(key input.KeyCode) {
		state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: key})
		state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: key})
		step()
	}
	expectSearch := func(directory, filename string) {
		t.Helper()
		settleFolderSearch(t, m)
		s := &m.folderSearch
		if s.directory != directory || s.scope.show || len(s.result.Files) != 1 || s.result.Files[0].Path != filename {
			t.Fatalf("scope = %q, suggestions shown = %v, matches = %+v (%s)", s.directory, s.scope.show, s.result.Files, s.message)
		}
		step()
		if field, _ := world.Get[engineui.TextField](entity); field.Value != directory {
			t.Fatalf("directory input displays %q after applying %q", field.Value, directory)
		}
		if !pencodeControlFocused(world, m.surface, "folder-search-query") {
			t.Fatal("completion did not return focus to the search field")
		}
	}
	typeDirectory("SRC/A")
	s := &m.folderSearch
	if s.scope.count != 2 || s.scope.matches[0] != "src/alpha" || s.scope.matches[1] != "src/archive" || s.count != 0 {
		t.Fatalf("pending scope produced suggestions %q and %d search rows", s.scope.matches[:s.scope.count], s.count)
	}
	key(input.KeyTab)
	expectSearch("src/alpha", "src/alpha/a.txt")

	typeDirectory("src/")
	key(input.KeyDown)
	key(input.KeyDown)
	key(input.KeyEnter)
	expectSearch("src/archive", "src/archive/b.txt")

	typeDirectory("alpha")
	row := editorContextBounds(t, m, folderSearchScopeRows[0])
	x, y := float64(row.X+row.Width/2), float64(row.Y+row.Height/2)
	state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
	step()
	state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x, Y: y})
	step()
	expectSearch("src/alpha", "src/alpha/a.txt")

	typeDirectory("./src/archive/")
	key(input.KeyEnter)
	expectSearch("src/archive", "src/archive/b.txt")

	typeDirectory("../")
	key(input.KeyEnter)
	if !s.scope.edited || s.directory != "src/archive" || s.count != 0 {
		t.Fatal("an invalid path changed the scope or left results actionable")
	}
	key(input.KeyEscape)
	settleFolderSearch(t, m)
	if !s.open || s.scope.value != "src/archive" || s.count != 1 {
		t.Fatal("Escape did not restore the last confirmed directory")
	}

	typeDirectory(".")
	editorContextClick(t, app, m, state, "folder-search-run")
	settleFolderSearch(t, m)
	if s.directory != "" || s.scope.value != "." || s.count != 3 {
		t.Fatal("the search button did not apply the project root", s.directory, s.message)
	}

	editorContextClick(t, app, m, state, "folder-search-suffixes")
	state.Enqueue(input.Event{Kind: input.EventTextInput, Text: ".md"})
	step()
	settleFolderSearch(t, m)
	if s.count != 1 || s.result.Files[0].Path != "src/apple.MD" {
		t.Fatal("typing a suffix did not narrow the search", s.result.Files)
	}
	control, _ := world.HTMLControl(m.surface, "folder-search-suffixes")
	field := world.Mut[engineui.TextField](control)
	field.Anchor, field.Caret = 0, len(field.Value)
	key(input.KeyBackspace)
	settleFolderSearch(t, m)
	if s.count != 3 || !s.filter.Empty() {
		t.Fatal("clearing the suffix did not restore all matches", s.message)
	}
}

func TestFolderSearchPopupFromContextAndNavigation(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	p, world := m.activeProjectState(), m.fontResources
	file := m.activeFile()
	m.updateActiveContent("中🙂 target target")
	fileContextRightClick(t, app, m, state, m.projectTreeRowID(p, file.Path))
	editorContextClick(t, app, m, state, "file-context-find")
	for range 3 {
		languageInteractionStep(t, app)
	}
	if !m.folderSearch.open || !pencodeControlFocused(world, m.surface, "folder-search-query") {
		control, ok := world.HTMLControl(m.surface, "folder-search-query")
		field, _ := world.Get[engineui.TextField](control)
		t.Fatalf("context did not open/focus popup: open=%v focus=%v control=%v found=%v field=%+v context=%+v", m.folderSearch.open, m.folderSearch.needsFocus, control, ok, field, m.fileContext)
	}
	emptyPanel := editorContextBounds(t, m, "folder-search-panel")
	m.handleFolderSearchEvent(world, "folder-search-query", "target", html.EventInput)
	settleFolderSearch(t, m)
	markPencodeRootDirtyByModel(world, m)
	languageInteractionStep(t, app)
	if m.folderSearch.count != 2 {
		t.Fatal(m.folderSearch.message)
	}
	if panel := editorContextBounds(t, m, "folder-search-panel"); panel.Y != emptyPanel.Y || panel.X != emptyPanel.X || panel.Width != 720 || emptyPanel.Height >= 200 || panel.Height <= emptyPanel.Height {
		t.Fatalf("expected results to expand the compact popup below its fields: empty=%+v results=%+v", emptyPanel, panel)
	}
	m.handleFolderSearchEvent(world, "folder-search-toggle", "", html.EventClick)
	markPencodeRootDirtyByModel(world, m)
	languageInteractionStep(t, app)
	if !m.folderSearch.replace {
		t.Fatal("replace toggle failed")
	}
	for _, zoom := range []int{100, 150, 70} {
		m.setZoom(world, zoom)
		languageInteractionStep(t, app)
		panel := editorContextBounds(t, m, "folder-search-panel")
		replace := editorContextBounds(t, m, "folder-search-replacement")
		root := editorContextBounds(t, m, "pencode-root")
		query := editorContextBounds(t, m, "folder-search-query")
		if panel.X < root.X || panel.X+panel.Width > root.X+root.Width+1 || panel.Y < root.Y || panel.Y+panel.Height > root.Y+root.Height+1 || query.Width < 100 || replace.X != query.X || replace.Y < query.Y+query.Height {
			t.Fatalf("popup or input rows misplaced at %d%%: panel=%+v root=%+v query=%+v replace=%+v", zoom, panel, root, query, replace)
		}
	}
	editorContextClick(t, app, m, state, "folder-search-result-2")
	for range 3 {
		languageInteractionStep(t, app)
	}
	field, _ := world.Get[engineui.TextField](m.editor.control)
	if m.folderSearch.open || field.Anchor != 10 || field.Caret != 16 || !field.Focused {
		t.Fatalf("navigation did not select exact match: %+v", field)
	}
}

func TestFolderSearchClickOpensFileAtMatch(t *testing.T) {
	for _, test := range []struct {
		name  string
		match int
		next  bool
		x     float32
	}{
		{name: "line number", x: 52},
		{name: "preview", match: 1, x: 120},
		{name: "next page", next: true, x: 120},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, m, _, state := languageInteractionFixture(t)
			p, world := m.activeProjectState(), m.fontResources
			name := "src/00.txt"
			for i := 1; i <= folderSearchPageSize; i++ {
				resourceTestWrite(t, p, fmt.Sprintf("src/%02d.txt", i), "中🙂 target")
			}
			resourceTestWrite(t, p, name, strings.Repeat("中🙂 target\n", folderSearchPageSize+1))
			m.openFolderSearch(p, "src", false)
			m.folderSearch.query = "target"
			m.startFolderSearch()
			settleFolderSearch(t, m)
			if m.folderSearch.count != 2*folderSearchPageSize+1 || m.folderSearch.pageCount() != 2 {
				t.Fatal(m.folderSearch.message)
			}
			if test.next {
				markPencodeRootDirtyByModel(world, m)
				languageInteractionStep(t, app)
				editorContextClick(t, app, m, state, "folder-search-result-0")
				if !m.folderSearch.fileCollapsed(0) || m.folderSearch.rows[m.folderSearch.index].match >= 0 {
					t.Fatal("clicking the file header did not fold the group")
				}
				name = fmt.Sprintf("src/%02d.txt", folderSearchPageSize)
				// Bind the first page before replacing its nodes and handlers.
				markPencodeRootDirtyByModel(world, m)
				languageInteractionStep(t, app)
				editorContextClick(t, app, m, state, "folder-search-next")
				if m.folderSearch.page != 1 || len(m.folderSearch.rows) != 2 {
					t.Fatal("the last page should contain one file and its match")
				}
				editorContextClick(t, app, m, state, "folder-search-previous")
				if !m.folderSearch.fileCollapsed(0) || m.folderSearch.rows[1].file != 1 {
					t.Fatal("turning pages lost the folded file")
				}
				editorContextClick(t, app, m, state, "folder-search-result-0")
				if m.folderSearch.fileCollapsed(0) || m.folderSearch.rows[1] != (folderSearchRow{0, 0}) {
					t.Fatal("clicking the header again did not restore its matches")
				}
				editorContextClick(t, app, m, state, "folder-search-next")
			}
			markPencodeRootDirtyByModel(world, m)
			languageInteractionStep(t, app)
			groups := m.folderSearch.nodes
			if len(groups) == 0 || hoverNodeText(groups[0].Children[:1]) != name {
				t.Fatal("page did not show a single heading for its matches")
			}
			if n := testing.AllocsPerRun(100, func() { m.bindFolderSearchResults(world) }); n != 0 {
				t.Fatalf("unchanged result bindings allocated %g times", n)
			}
			r := editorContextBounds(t, m, "folder-search-result-"+strconv.Itoa(test.match+1))
			x, y := float64(r.X+test.x), float64(r.Y+r.Height/2)
			state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
			state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x, Y: y})
			languageInteractionStep(t, app)
			if err := awaitFileIO(t, m); err != nil {
				t.Fatal(err)
			}
			markPencodeRootDirtyByModel(world, m)
			for range 3 {
				languageInteractionStep(t, app)
			}
			field, _ := world.Get[engineui.TextField](m.editor.control)
			start := 3 + test.match*10
			if m.folderSearch.open || m.activeFile().Path != name || field.Anchor != start || field.Caret != start+6 || !field.Focused {
				t.Fatalf("click did not open/select the match: open=%v path=%q anchor=%d caret=%d focused=%v", m.folderSearch.open, m.activeFile().Path, field.Anchor, field.Caret, field.Focused)
			}
		})
	}
}

func TestFolderSearchReplaceAllIncludesUndisplayedResults(t *testing.T) {
	m, p, _, _ := delayedFileModel(t)
	t.Cleanup(m.closeFolderSearchWorker)
	value := strings.Repeat("old ", protocol.TextSearchLimit+7)
	resourceTestWrite(t, p, "many.txt", value)
	resourceTestWrite(t, p, "z.txt", "old")
	resourceTestWrite(t, p, "excluded.md", "old")
	resourceTestWrite(t, p, "open.md", "old")
	openProjectFile(p, "open.md")
	m.syncActiveProjectFields()
	m.updateActiveContent("unsaved old")
	m.openFolderSearch(p, "", true)
	m.folderSearch.query, m.folderSearch.replacement = "old", "new"
	m.handleFolderSearchEvent(nil, "folder-search-suffixes", "txt", html.EventInput)
	settleFolderSearch(t, m)
	if !m.folderSearch.result.Truncated || m.folderSearch.count != protocol.TextSearchLimit+8 || len(m.folderSearch.result.Files) != 2 {
		t.Fatal("display cap lost matching files", m.folderSearch.message)
	}
	m.replaceFolderSearch(true)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"many.txt", "z.txt"} {
		data, err := os.ReadFile(filepath.Join(p.Path, name))
		if err != nil || strings.Contains(string(data), "old") || !strings.Contains(string(data), "new") {
			t.Fatal("replace all missed undisplayed matches", name, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(p.Path, "excluded.md")); err != nil || string(data) != "old" || p.Files["open.md"].content() != "unsaved old" {
		t.Fatal("replace all changed a file outside the suffix filter", err)
	}
}

func TestFolderSearchRejectsOutdatedBufferSnapshots(t *testing.T) {
	m, p, g, unblock := delayedFileModel(t)
	t.Cleanup(m.closeFolderSearchWorker)
	resourceTestWrite(t, p, "open.txt", "old")
	openProjectFile(p, "open.txt")
	m.syncActiveProjectFields()
	m.openFolderSearch(p, "", false)
	g.pause.Store(true)
	m.folderSearch.query = "old"
	m.startFolderSearch()
	awaitFileGate(t, g)
	m.updateActiveContent("new unsaved")
	unblock()
	settleFolderSearch(t, m)
	if m.folderSearch.count != 0 {
		t.Fatal("stale search results were accepted")
	}
	m.folderSearch.query = "new"
	m.startFolderSearch()
	settleFolderSearch(t, m)
	if m.folderSearch.count != 1 {
		t.Fatal("search did not retry using current buffer", m.folderSearch.message)
	}
}

func TestFolderReplaceRetainsTypingDuringBackgroundIO(t *testing.T) {
	m, p, g, unblock := delayedFileModel(t)
	t.Cleanup(m.closeFolderSearchWorker)
	resourceTestWrite(t, p, "a.txt", "old")
	resourceTestWrite(t, p, "z.txt", "old")
	openProjectFile(p, "z.txt")
	m.syncActiveProjectFields()
	m.openFolderSearch(p, "", true)
	m.folderSearch.query, m.folderSearch.replacement = "old", "new"
	m.startFolderSearch()
	settleFolderSearch(t, m)
	g.pause.Store(true)
	m.replaceFolderSearch(true)
	awaitFileGate(t, g)
	m.updateActiveContent("newer typing old")
	unblock()
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	if m.activeContent() != "newer typing old" || !strings.Contains(p.Status, "失败") {
		t.Fatal("background replace overwrote newer typing", m.activeContent(), p.Status)
	}
}

func TestFolderSearchNavigationActivatesItsProject(t *testing.T) {
	m, first, _, _ := delayedFileModel(t)
	t.Cleanup(m.closeFolderSearchWorker)
	other := &pencodeProject{Path: t.TempDir(), Files: make(map[string]*openFile)}
	attachPencodeProject(t, other, m.backend)
	m.projects = append(m.projects, other)
	resourceTestWrite(t, other, "target.txt", "中🙂 target")
	m.openFolderSearch(other, "", false)
	m.folderSearch.query = "target"
	m.startFolderSearch()
	settleFolderSearch(t, m)
	if m.activeProjectState() != first {
		t.Fatal("search switched project before navigation")
	}
	m.activateFolderSearchRow(nil, m.folderSearch.index)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	if m.activeProjectState() != other || m.activeFile() == nil || m.activeFile().Path != "target.txt" || m.activeFile().editorView.anchor != 3 || m.activeFile().editorView.caret != 9 {
		t.Fatal("navigation did not activate the target project/document")
	}
}

func TestFolderSearchDenseFilePage(t *testing.T) {
	app, m, _, _ := languageInteractionFixture(t)
	p, s := m.activeProjectState(), &m.folderSearch
	content := strings.Repeat("needle\n", 200)
	for i := range folderSearchPageSize + 1 {
		resourceTestWrite(t, p, fmt.Sprintf("dense/%02d.txt", i), content)
	}
	m.openFolderSearch(p, "dense", false)
	m.handleFolderSearchEvent(nil, "folder-search-query", "needle", html.EventInput)
	settleFolderSearch(t, m)
	if !s.result.Truncated || s.count != 2600 || s.pageCount() != 2 || len(s.rows) != 201*folderSearchPageSize {
		t.Fatalf("incomplete dense file page: %s (%d rows)", s.message, len(s.rows))
	}
	if strings.Contains(s.message, "2000") || s.detail == "" {
		t.Fatal("preview details should be outside the summary", s.message, s.detail)
	}
	world := m.fontResources
	markPencodeRootDirtyByModel(world, m)
	languageInteractionStep(t, app)
	list, _ := world.HTMLNode(m.surface, "folder-search-results")
	area, ok := list.ScrollContainer()
	if !ok {
		t.Fatal("missing result viewport")
	}
	scroll := world.Mut[scene.UIScroll](area)
	if scroll.ContentSize[1] < float32(len(s.rows)*folderSearchRowHeight) || len(s.view.clicks) > folderSearchWindowSize {
		t.Fatal("dense page did not bound its rendered rows", scroll.ContentSize[1], len(s.view.clicks))
	}
	scroll.Position[1] = -150 * folderSearchRowHeight
	for range 3 {
		languageInteractionStep(t, app)
	}
	if s.first == 0 {
		t.Fatal("scrolling did not move the preview window")
	}
	if _, ok := world.HTMLNode(m.surface, "folder-search-result-150"); !ok {
		t.Fatal("scrolled match was not rendered")
	}
	m.changeFolderSearchPage(1)
	settleFolderSearch(t, m)
	if len(s.rows) != 201 || s.rows[200] != (folderSearchRow{12, 199}) || s.fileMatches(12)[199].Line != 200 {
		t.Fatal("last page lost preview locations after truncation")
	}
}

func TestFolderSearchToolbar(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	world, s := m.fontResources, &m.folderSearch
	s.open, s.project, s.message = true, m.activeProjectState(), "406309 处匹配 · 833 个文件"
	for i := range folderSearchPageSize + 1 {
		s.result.Files = append(s.result.Files, protocol.SearchFile{Path: fmt.Sprintf("%d.go", i), Matches: []protocol.TextMatch{{Preview: "match", Line: 1, Column: 1}}})
	}
	s.rebuildPage(folderSearchRow{})
	markPencodeRootDirtyByModel(world, m)
	for _, test := range []struct{ zoom, size int }{
		{70, pencodeDefaultUIFontSize},
		{150, pencodeMaxUIFontSize},
		{100, pencodeDefaultUIFontSize},
	} {
		zoom := test.zoom
		world.Mut[html.Surface](m.surface).FontSize = float64(test.size)
		m.setZoom(world, zoom)
		for range 2 {
			languageInteractionStep(t, app)
		}
		stat := editorContextBounds(t, m, "folder-search-status")
		button := editorContextBounds(t, m, "folder-search-fold-all")
		if stat.Height < float32(test.size)*1.25 || stat.X+stat.Width > button.X {
			t.Fatalf("toolbar at %d%%: status=%+v button=%+v", zoom, stat, button)
		}
		found := false
		for entity, text := range world.Query[scene.Text2D]() {
			if v := text.Ref().Text().String(); v == "" || !strings.Contains(s.message, v) || len(v) < 3 {
				continue
			}
			found = true
			transform := world.Ref[scene.UIGlobalTransform](entity)
			clip, clipped := transform.ClipRect()
			y := transform.Matrix[13]
			height := text.Ref().LineHeight * transform.Matrix[5]
			if clipped && (y < clip.Y-1 || y+height > clip.Y+clip.Height+1) {
				t.Fatalf("summary line clipped at %d%%: y=%g height=%g clip=%+v", zoom, y, height, clip)
			}
		}
		if !found {
			t.Fatal("missing search summary text")
		}
	}
	checkAction := func(label, icon string) {
		t.Helper()
		button, _ := world.HTMLNode(m.surface, "folder-search-fold-all")
		image, _ := world.HTMLNode(m.surface, "folder-search-fold-all-icon")
		title, _ := button.Attribute("title")
		accessible, _ := button.Attribute("aria-label")
		src, _ := image.Attribute("src")
		if title != m.tr(label) || accessible != title || src != m.themedIcon(icon, "icon.foreground") {
			t.Fatalf("toolbar action: title=%q accessible=%q icon=%q", title, accessible, src)
		}
	}
	checkAction("全部收起", "icons/list-collapse.svg")
	editorContextClick(t, app, m, state, "folder-search-fold-all")
	checkAction("全部展开", "icons/list-expand.svg")
	if len(s.rows) != folderSearchPageSize || s.rows[s.index].match != -1 {
		t.Fatal("collapse all left visible matches")
	}
	editorContextClick(t, app, m, state, "folder-search-next")
	if len(s.rows) != 1 {
		t.Fatal("collapse all missed the next page")
	}
	editorContextClick(t, app, m, state, "folder-search-result-0")
	checkAction("全部收起", "icons/list-collapse.svg")
	editorContextClick(t, app, m, state, "folder-search-fold-all")
	checkAction("全部展开", "icons/list-expand.svg")
	button, _ := world.HTMLControl(m.surface, "folder-search-fold-all")
	world.Focus(button)
	state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyEnter})
	state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyEnter})
	languageInteractionStep(t, app)
	checkAction("全部收起", "icons/list-collapse.svg")
	editorContextClick(t, app, m, state, "folder-search-previous")
	if len(s.rows) != 2*folderSearchPageSize || !s.open {
		t.Fatal("expand all missed the first page")
	}
}
