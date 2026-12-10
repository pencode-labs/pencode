package workbench

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	engineui "github.com/onix-engine/onix/ui"
	"github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/protocol"
)

func settleFolderSearch(t *testing.T, m *workspaceModel) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for m.folderSearch.busy {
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
	if len(m.folderSearch.rows) != 4 {
		t.Fatalf("rows=%v, message=%s", m.folderSearch.rows, m.folderSearch.message)
	}
	m.replaceFolderSearch(false)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	settleFolderSearch(t, m)
	if len(m.folderSearch.rows) != 3 {
		t.Fatal("single replace changed wrong number of matches", m.folderSearch.message)
	}
	m.replaceFolderSearch(true)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	settleFolderSearch(t, m)
	if len(m.folderSearch.rows) != 0 || p.Files["src/open.txt"].content() != "unsaved new new" {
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
	if m.folderSearch.replacing || len(m.folderSearch.rows) != 0 || !strings.Contains(owner.Status, "1") {
		t.Fatalf("replacement did not update the initiating search: %q, %d matches", owner.Status, len(m.folderSearch.rows))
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
	if len(m.folderSearch.rows) != 2 {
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
	resourceTestWrite(t, project, "src/apple.txt", "needle")
	m.startProjectScan(project, treeScanDisk)
	step := func() { languageInteractionStep(t, app) }
	waitPencodeProjectScan(t, project, step)
	m.openFolderSearch(project, "src", false)
	m.folderSearch.query = "needle"
	m.startFolderSearch()
	markPencodeRootDirtyByModel(world, m)
	step()
	settleFolderSearch(t, m)
	if len(m.folderSearch.rows) != 3 {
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
	if s.scope.count != 2 || s.scope.matches[0] != "src/alpha" || s.scope.matches[1] != "src/archive" || len(s.rows) != 0 {
		t.Fatalf("pending scope produced suggestions %q and %d search rows", s.scope.matches[:s.scope.count], len(s.rows))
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
	if !s.scope.edited || s.directory != "src/archive" || len(s.rows) != 0 {
		t.Fatal("an invalid path changed the scope or left results actionable")
	}
	key(input.KeyEscape)
	settleFolderSearch(t, m)
	if !s.open || s.scope.value != "src/archive" || len(s.rows) != 1 {
		t.Fatal("Escape did not restore the last confirmed directory")
	}

	typeDirectory(".")
	editorContextClick(t, app, m, state, "folder-search-run")
	settleFolderSearch(t, m)
	if s.directory != "" || s.scope.value != "." || len(s.rows) != 3 {
		t.Fatal("the search button did not apply the project root", s.directory, s.message)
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
	if len(m.folderSearch.rows) != 2 {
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
	editorContextClick(t, app, m, state, "folder-search-result-1")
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
		index int
		y     float32
	}{
		{name: "path", y: 10},
		{name: "preview", y: 34},
		{name: "next page", index: folderSearchPageSize, y: 34},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, m, _, state := languageInteractionFixture(t)
			p, world := m.activeProjectState(), m.fontResources
			const name = "src/target.txt"
			resourceTestWrite(t, p, name, strings.Repeat("中🙂 target\n", folderSearchPageSize+1))
			m.openFolderSearch(p, "src", false)
			m.folderSearch.query = "target"
			m.startFolderSearch()
			settleFolderSearch(t, m)
			if len(m.folderSearch.rows) != folderSearchPageSize+1 {
				t.Fatal(m.folderSearch.message)
			}
			if test.index >= folderSearchPageSize {
				// Bind the first page before replacing its nodes and handlers.
				markPencodeRootDirtyByModel(world, m)
				languageInteractionStep(t, app)
				editorContextClick(t, app, m, state, "folder-search-next")
			}
			markPencodeRootDirtyByModel(world, m)
			languageInteractionStep(t, app)
			if n := testing.AllocsPerRun(100, func() { m.bindFolderSearchResults(world) }); n != 0 {
				t.Fatalf("unchanged result bindings allocated %g times", n)
			}
			r := editorContextBounds(t, m, "folder-search-result-"+strconv.Itoa(test.index))
			x, y := float64(r.X+120), float64(r.Y+test.y)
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
			start := 3 + test.index*10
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
	m.openFolderSearch(p, "", true)
	m.folderSearch.query, m.folderSearch.replacement = "old", "new"
	m.startFolderSearch()
	settleFolderSearch(t, m)
	if !m.folderSearch.result.Truncated || len(m.folderSearch.rows) != protocol.TextSearchLimit || len(m.folderSearch.result.Files) != 2 {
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
	if len(m.folderSearch.rows) != 0 {
		t.Fatal("stale search results were accepted")
	}
	m.folderSearch.query = "new"
	m.startFolderSearch()
	settleFolderSearch(t, m)
	if len(m.folderSearch.rows) != 1 {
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
	m.openFolderSearchMatch(nil, 0)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	if m.activeProjectState() != other || m.activeFile() == nil || m.activeFile().Path != "target.txt" || m.activeFile().editorView.anchor != 3 || m.activeFile().editorView.caret != 9 {
		t.Fatal("navigation did not activate the target project/document")
	}
}
