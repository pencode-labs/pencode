package workbench

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/onix-engine/onix"
	"github.com/pencode-labs/pencode/protocol"
)

type pencodeScanTestFS struct {
	fs.FS
	beforeReadDir func(string) error
}

func (source pencodeScanTestFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if err := source.beforeReadDir(name); err != nil {
		return nil, err
	}
	return fs.ReadDir(source.FS, name)
}

func waitPencodeProjectScan(t testing.TB, project *pencodeProject, step func()) {
	t.Helper()
	t.Cleanup(project.stopScan)
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for project.scan != nil {
		step()
		if project.scan == nil {
			return
		}
		select {
		case <-timeout.C:
			t.Fatal("project scan did not finish")
		case <-ticker.C:
		}
	}
}

func waitPencodeScanSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("scan did not reach filesystem barrier")
	}
}

func waitPencodeScanStopped(t *testing.T, scan *pencodeProjectScan) {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case _, ok := <-scan.results:
			if !ok {
				return
			}
		case <-timeout.C:
			t.Fatal("cancelled scan did not exit")
		}
	}
}

func TestPencodeLoadProjectDefersTreeWithoutOpeningFiles(t *testing.T) {
	dir := t.TempDir()
	for _, directory := range []string{"src", ".git", "node_modules", "dist"} {
		if err := os.Mkdir(filepath.Join(dir, directory), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, directory, "first.go"), []byte("package first\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0644); err != nil {
		t.Fatal(err)
	}
	model := workspaceModel{backend: newPencodeBackend(t), activeProjectIndex: -1}
	if err := loadProjectAndWait(t, &model, dir); err != nil {
		t.Fatal(err)
	}
	project := model.activeProjectState()
	t.Cleanup(project.stopScan)
	if model.screen != pencodeWorkspace || project.scan == nil || len(project.Entries) != 0 || model.activeFile() != nil {
		t.Fatal("opening a project waited for tree data or opened a file")
	}
	scan := project.scan
	if err := loadProjectAndWait(t, &model, dir); err != nil {
		t.Fatal(err)
	}
	if model.activeProjectState() != project || project.scan != scan || len(model.projects) != 1 {
		t.Fatal("reopening a project restarted its scan")
	}
	waitPencodeProjectScan(t, project, func() { model.pollFileIO(); model.pollProjectScans() })
	if model.activeFile() != nil || len(project.Files) != 0 || len(project.Tabs) != 0 || project.ActivePath != "" || project.PreviewPath != "" || project.Status != "" {
		t.Fatalf("opening a project opened a file or left a status: %+v", project)
	}
	want := []string{"dist", "dist/first.go", "node_modules", "node_modules/first.go", "src", "src/first.go", "main.go"}
	if len(project.Entries) != len(want) {
		t.Fatalf("unexpected tree entries: %+v", project.Entries)
	}
	for i, entry := range project.Entries {
		if entry.Path != want[i] || int(entry.Depth) != strings.Count(want[i], "/") {
			t.Fatalf("tree entry %d = %+v, want %q", i, entry, want[i])
		}
	}
	if allocations := testing.AllocsPerRun(100, func() {
		if model.pollProjectScans() {
			t.Fatal("completed scan changed the model")
		}
	}); allocations != 0 {
		t.Fatalf("idle scan polling allocated %g times", allocations)
	}
}

func TestPencodeScanShowsRootBeforeWatchIsReady(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".git", "node_modules", "dist"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name, "child.go"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	const rootFiles = 520
	for i := range rootFiles {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("file-%03d.go", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := &pencodeProject{Path: root, Status: pencodeTreeLoading}
	connectPencodeProject(t, p)
	ready := make(chan struct{})
	wakes := make(chan struct{}, 1)
	p.scan = newBackendProjectScan(p.backend, p.workspace, treeScanInitial, 0, -1, nil, func() {
		select {
		case wakes <- struct{}{}:
		default:
		}
	}, ready)
	t.Cleanup(p.stopScan)
	m := workspaceModel{projects: []*pencodeProject{p}, activeProjectIndex: 0}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for len(p.Entries) < rootFiles+2 {
		m.pollProjectScans()
		if len(p.Entries) == rootFiles+2 {
			break
		}
		select {
		case <-wakes:
		case <-deadline.C:
			t.Fatal("root listing waited for recursive watch setup")
		}
	}
	if p.scan == nil || p.index != 0 || p.Entries[0].Path != "dist" || p.Entries[1].Path != "node_modules" {
		t.Fatal("root preview started indexing before the watch was ready or lost directory ordering")
	}
	for _, entry := range p.Entries {
		if entry.Depth != 0 || skipProjectEntry(entry.Name()) {
			t.Fatalf("preview included a nested or excluded entry: %+v", entry)
		}
	}
	if allocations := testing.AllocsPerRun(100, func() {
		if m.pollProjectScans() {
			t.Fatal("waiting for the watch changed the root preview")
		}
	}); allocations != 0 {
		t.Fatalf("waiting for the watch allocated %g times", allocations)
	}
	// Changes made during watch setup must be reconciled by the real index.
	if err := os.Remove(filepath.Join(root, "file-519.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "added.go"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	close(ready)
	waitPencodeProjectScan(t, p, func() { m.pollProjectScans() })
	if len(p.Entries) != rootFiles+4 || p.index == 0 || p.Status != "" {
		t.Fatalf("index did not replace the preview: count=%d status=%q", len(p.Entries), p.Status)
	}
	for i, name := range []string{"dist", "dist/child.go", "node_modules", "node_modules/child.go", "added.go"} {
		if p.Entries[i].Path != name {
			t.Fatalf("index order at %d: got %q, want %q", i, p.Entries[i].Path, name)
		}
	}
	for i := range rootFiles - 1 {
		if want := fmt.Sprintf("file-%03d.go", i); p.Entries[i+5].Path != want {
			t.Fatalf("index lost or duplicated a root file: got %q, want %q", p.Entries[i+5].Path, want)
		}
	}
}

func TestPencodeScanKeepsRootSiblingsWhileIndexingSubtree(t *testing.T) {
	a := treeEntry{Path: "a", IsDir: true}
	z := treeEntry{Path: "z", IsDir: true}
	main := treeEntry{Path: "main.go", Openable: true}
	child := treeEntry{Path: "a/child.go", Depth: 1, Openable: true}
	scan := &pencodeProjectScan{cancel: func() {}, results: make(chan *pencodeTreeBatch, 1), buffers: make(chan *pencodeTreeBatch, 2)}
	p := &pencodeProject{scan: scan, ExpandedDirs: map[string]bool{"a": true}}
	m := workspaceModel{projects: []*pencodeProject{p}, activeProjectIndex: 0}
	for _, step := range []struct {
		want  []treeEntry
		batch pencodeTreeBatch
	}{
		{batch: pencodeTreeBatch{preview: true, count: 3, entries: [pencodeTreeBatchSize]treeEntry{a, z, main}}, want: []treeEntry{a, z, main}},
		{batch: pencodeTreeBatch{index: 7, count: 1, entries: [pencodeTreeBatchSize]treeEntry{a}}, want: []treeEntry{a, z, main}},
		{batch: pencodeTreeBatch{index: 7, count: 1, entries: [pencodeTreeBatchSize]treeEntry{child}}, want: []treeEntry{a, child, z, main}},
		{batch: pencodeTreeBatch{index: 7, count: 2, done: true, entries: [pencodeTreeBatchSize]treeEntry{z, main}}, want: []treeEntry{a, child, z, main}},
	} {
		scan.results <- &step.batch
		if !m.pollProjectScans() || !slices.EqualFunc(p.Entries, step.want, func(a, b treeEntry) bool {
			return a.Path == b.Path && a.Depth == b.Depth && a.IsDir == b.IsDir && a.Openable == b.Openable
		}) {
			t.Fatalf("partial index hid root siblings or duplicated entries: %+v", p.Entries)
		}
		rows := p.visibleTreeRows(&m)
		if len(rows) != len(step.want) {
			t.Fatalf("expanded subtree or root siblings are hidden: %v", rows)
		}
		<-scan.buffers
	}
	if p.scan != nil || p.index != 7 || !p.ExpandedDirs["a"] {
		t.Fatal("index completion discarded the directory expansion")
	}
}

func TestPencodeScanPublishesBeforeSlowSubtreeAndKeepsUserEdits(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	source := pencodeScanTestFS{
		FS: fstest.MapFS{"a/child.go": &fstest.MapFile{}, "main.go": &fstest.MapFile{Data: []byte("package main\n")}},
		beforeReadDir: func(name string) error {
			if name == "a" {
				close(entered)
				<-release
			}
			return nil
		},
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "chosen.go"), []byte("package chosen\n"), 0644); err != nil {
		t.Fatal(err)
	}
	project := &pencodeProject{Path: dir, Files: make(map[string]*openFile), Status: pencodeTreeLoading}
	connectPencodeProject(t, project)
	project.scan = newPencodeProjectScan(func(name string) ([]fs.DirEntry, error) { return fs.ReadDir(source, name) }, nil)
	t.Cleanup(project.stopScan)
	model := workspaceModel{backend: project.backend, projects: []*pencodeProject{project}, activeProjectIndex: 0}
	t.Cleanup(model.stopFileIO)
	waitPencodeScanSignal(t, entered)
	if !model.pollProjectScans() || len(project.Entries) != 1 || project.Entries[0].Path != "a" || project.scan == nil {
		t.Fatal("first directory was not available while its subtree was blocked")
	}
	if allocations := testing.AllocsPerRun(100, func() {
		if model.pollProjectScans() {
			t.Fatal("blocked scan changed the model")
		}
	}); allocations != 0 {
		t.Fatalf("pending scan polling allocated %g times", allocations)
	}
	openProjectFile(project, "chosen.go")
	file := project.Files["chosen.go"]
	file.contentSnapshot, file.Dirty = snapshotText("package edited\n"), true
	model.syncActiveProjectFields()
	unblock()
	waitPencodeProjectScan(t, project, func() { model.pollFileIO(); model.pollProjectScans() })
	if model.activeFile() != file || file.content() != "package edited\n" || !file.Dirty || len(project.Files) != 1 || project.PreviewPath != "" {
		t.Fatal("scan completion overwrote the user's file or edits")
	}
}

func TestPencodeScanBatchesInvalidateQuickOpen(t *testing.T) {
	root := t.TempDir()
	const fileCount = 3000
	for index := range fileCount {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("file-%04d.go", index)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	project := &pencodeProject{Path: root, Files: make(map[string]*openFile)}
	connectPencodeProject(t, project)
	project.scan = newBackendProjectScan(project.backend, project.workspace, treeScanInitial, 0, -1, nil, nil, nil)
	t.Cleanup(project.stopScan)
	model := workspaceModel{backend: project.backend, projects: []*pencodeProject{project}, viewProject: project, activeProjectIndex: 0, pencodeProjectInteraction: pencodeProjectInteraction{quickQuery: "file-2999"}}
	model.refreshQuickMatches()
	if model.quickCount != 0 {
		t.Fatal("empty project returned a quick-open match")
	}
	waitPencodeProjectScan(t, project, func() {
		before := len(project.Entries)
		model.pollProjectScans()
		if len(project.Entries)-before > pencodeTreeFrameBatches*pencodeTreeBatchSize {
			t.Fatal("one frame consumed an unbounded number of entries")
		}
		model.refreshQuickMatches()
	})
	settleQuick(t, &model)
	if len(project.Entries) != fileCount || model.quickCount != 1 || model.quickMatches[0] != "file-2999.go" {
		t.Fatalf("progressive index missed a file: entries=%d matches=%v", len(project.Entries), model.quickMatches)
	}
}

func TestPencodeScanCancellationUnblocksBufferBackpressure(t *testing.T) {
	source := make(fstest.MapFS)
	for index := range 1024 {
		source[fmt.Sprintf("file-%04d.go", index)] = &fstest.MapFile{}
	}
	wakes := make(chan struct{}, 2)
	scan := newPencodeProjectScan(func(name string) ([]fs.DirEntry, error) { return fs.ReadDir(source, name) }, func() { wakes <- struct{}{} })
	defer scan.cancel()
	waitPencodeScanSignal(t, wakes)
	waitPencodeScanSignal(t, wakes)
	scan.cancel()
	waitPencodeScanStopped(t, scan)
}

func TestPencodeScanWakesIdleWorkspace(t *testing.T) {
	app, session := newPencodeTestApp(t)
	sourceWait(t, app, session.active.model)
	app.SetRenderMode(onix.RenderOnDemand)
	app.SetIdleEnabled(true)
	model := session.active.model
	project := model.activeProjectState()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	files := make(fstest.MapFS)
	for index := range 3000 {
		files[fmt.Sprintf("src/file-%04d.go", index)] = &fstest.MapFile{}
	}
	source := pencodeScanTestFS{FS: files, beforeReadDir: func(name string) error {
		if name == "." {
			close(entered)
			<-release
		}
		return nil
	}}
	project.Entries = nil
	scan := newPencodeProjectScan(func(name string) ([]fs.DirEntry, error) { return fs.ReadDir(source, name) }, model.backgroundWake())
	project.scan = scan
	t.Cleanup(project.stopScan)
	waitPencodeScanSignal(t, entered)
	step := func() bool {
		t.Helper()
		rendered, err := app.Step()
		if err != nil {
			t.Fatal(err)
		}
		return rendered
	}
	markPencodeRootDirtyByModel(model.fontResources, model)
	step()
	if step() {
		t.Fatal("waiting for filesystem reads kept rendering an idle workspace")
	}
	unblock()
	waitPencodeProjectScan(t, project, func() { step() })
	if len(project.Entries) != len(files)+1 {
		t.Fatal("idle workspace did not receive all scan batches")
	}
	// Consume a wake posted concurrently with the completion frame.
	waitPencodeScanStopped(t, scan)
	step()
	if step() {
		t.Fatal("completed scan prevented the workspace returning to idle")
	}
}

func TestPencodeRefreshAndCloseDiscardStaleScans(t *testing.T) {
	for _, closeProject := range []bool{false, true} {
		t.Run(fmt.Sprintf("close=%v", closeProject), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "fresh.go"), nil, 0644); err != nil {
				t.Fatal(err)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			source := pencodeScanTestFS{
				FS: fstest.MapFS{"old/obsolete.go": &fstest.MapFile{}},
				beforeReadDir: func(name string) error {
					if name == "old" {
						close(entered)
						<-release
					}
					return nil
				},
			}
			project := &pencodeProject{Path: dir, Files: make(map[string]*openFile)}
			connectPencodeProject(t, project)
			old := newPencodeProjectScan(func(name string) ([]fs.DirEntry, error) { return fs.ReadDir(source, name) }, nil)
			project.scan = old
			t.Cleanup(project.stopScan)
			model := workspaceModel{backend: project.backend, projects: []*pencodeProject{project}, activeProjectIndex: 0}
			t.Cleanup(model.stopFileIO)
			waitPencodeScanSignal(t, entered)
			if closeProject {
				model.closeProject(project)
			} else {
				model.reloadProjectFromDisk(project)
			}
			unblock()
			waitPencodeScanStopped(t, old)
			if closeProject {
				if model.pollProjectScans() || len(model.projects) != 0 || len(project.Entries) != 0 || model.screen != pencodeLauncher {
					t.Fatal("closed project was restored by a stale result")
				}
			} else {
				waitPencodeProjectScan(t, project, func() { model.pollFileIO(); model.pollProjectScans() })
				if len(project.Entries) != 1 || project.Entries[0].Path != "fresh.go" || project.Status != "已从磁盘重新加载" {
					t.Fatalf("refresh applied a stale result: %+v", project.Entries)
				}
			}
		})
	}
}

func TestPencodeScanContinuesPastUnreadableSubtrees(t *testing.T) {
	source := pencodeScanTestFS{
		FS: fstest.MapFS{"a/hidden.go": &fstest.MapFile{}, "main.go": &fstest.MapFile{Data: []byte("package main\n")}},
		beforeReadDir: func(name string) error {
			if name == "a" {
				return fs.ErrPermission
			}
			return nil
		},
	}
	project := &pencodeProject{Path: "fixture", Files: make(map[string]*openFile)}
	project.scan = newPencodeProjectScan(func(name string) ([]fs.DirEntry, error) { return fs.ReadDir(source, name) }, nil)
	model := workspaceModel{backend: project.backend, projects: []*pencodeProject{project}, activeProjectIndex: 0}
	t.Cleanup(model.stopFileIO)
	waitPencodeProjectScan(t, project, func() { model.pollFileIO(); model.pollProjectScans() })
	if len(project.Entries) != 2 || project.Entries[1].Path != "main.go" || model.activeFile() != nil || !strings.Contains(project.Status, fs.ErrPermission.Error()) {
		t.Fatalf("unreadable subtree hid remaining files: entries=%+v status=%q", project.Entries, project.Status)
	}
}

func BenchmarkProjectTreeRefresh(b *testing.B) {
	r := sourceTestRepository(b)
	sourceTestGit(b, r, "init", "-q", "nested")
	for i := range 16 {
		for j := range 128 {
			sourceTestWrite(b, r, fmt.Sprintf("nested/dir-%02d/source-file-%03d.go", i, j), "")
		}
	}
	p := &pencodeProject{Path: r.Root}
	attachPencodeProject(b, p, r.Backend)
	m := workspaceModel{projects: []*pencodeProject{p}, activeProjectIndex: 0}
	watch := r.Backend.WatchFiles(p.Path)
	if _, err := watch.Next(b.Context(), nil); err != nil {
		b.Fatal(err)
	}
	m.startProjectScan(p, treeScanInitial)
	waitPencodeProjectScan(b, p, func() { m.pollProjectScans() })
	from, to := "nested/dir-08/source-file-064.go", "nested/dir-08/source-file-064a.go"
	b.ReportAllocs()
	for b.Loop() {
		if err := os.Rename(filepath.Join(p.Path, from), filepath.Join(p.Path, to)); err != nil {
			b.Fatal(err)
		}
		if _, err := watch.Next(b.Context(), nil); err != nil {
			b.Fatal(err)
		}
		m.startProjectScan(p, treeScanChanges)
		waitPencodeProjectScan(b, p, func() { m.pollProjectScans() })
		if !slices.ContainsFunc(p.Entries, func(e treeEntry) bool { return e.Path == to }) {
			b.Fatal("missing renamed file", to, p.Status)
		}
		from, to = to, from
	}
}

func TestStagedTreeSplicesAcrossPages(t *testing.T) {
	directory := func(path string, depth uint16) treeEntry { return treeEntry{Path: path, IsDir: true, Depth: depth} }
	file := func(path string, depth uint16) treeEntry { return treeEntry{Path: path, Openable: true, Depth: depth} }
	base := []treeEntry{directory("b", 0), directory("b/z", 1), file("b/z/a", 2), file("b/a", 1), file("a", 0), file("c", 0)}
	ignored := slices.Clone(base)
	ignored[0].Ignored, ignored[4].Ignored = true, true
	trees := [][]treeEntry{nil, base, ignored, {directory("a", 0), file("a/child", 1), file("b", 0), file("d", 0)}}
	for _, old := range trees {
		for _, want := range trees {
			p := &pencodeProject{Entries: slices.Clone(old)}
			var scan pencodeProjectScan
			for _, row := range want {
				scan.stage(p.Entries, []treeEntry{row})
			}
			if !slices.Equal(p.Entries, old) {
				t.Fatal("partial scan changed the visible tree")
			}
			scan.commit(p)
			if !slices.Equal(p.Entries, want) {
				t.Fatalf("refresh %v to %v produced %v", old, want, p.Entries)
			}
		}
	}
	p := &pencodeProject{Entries: slices.Clone(base)}
	if n := testing.AllocsPerRun(100, func() {
		var scan pencodeProjectScan
		scan.stage(p.Entries, base)
		if scan.commit(p) {
			t.Fatal("identical rows changed the tree")
		}
	}); n != 0 {
		t.Fatalf("identical snapshot allocated %g times", n)
	}
	// An insertion at the front shifts every row but stages only one.
	var scan pencodeProjectScan
	scan.stage(base, []treeEntry{directory("a", 0)})
	scan.stage(base, base)
	if len(scan.entries) != 1 {
		t.Fatalf("insertion copied %d entries", len(scan.entries))
	}
}

func TestIndexEditsMergeOverlappingMoves(t *testing.T) {
	old := []treeEntry{{Path: "a"}, {Path: "b"}, {Path: "c"}, {Path: "d"}, {Path: "e"}, {Path: "f"}}
	added := []treeEntry{{Path: "x"}, {Path: "y"}, {Path: "z"}}
	for _, edits := range [][]protocol.IndexEdit{
		{{Start: 0, Removed: 2}, {Start: 5, Inserted: 3}},
		{{Start: 0, Inserted: 2}, {Start: 3, Removed: 2}, {Start: 6, Inserted: 1}},
		{{Start: 1, Removed: 4}, {Start: 6, Inserted: 1}},
		{{Start: 0, Removed: 2}, {Start: 4, Removed: 2}},
		{{Start: 0, Inserted: 1}, {Start: 4, Inserted: 2}},
	} {
		var want []treeEntry
		offset, inserts := 0, 0
		for _, e := range edits {
			want = append(want, old[offset:e.Start]...)
			want = append(want, added[inserts:inserts+e.Inserted]...)
			offset, inserts = e.Start+e.Removed, inserts+e.Inserted
		}
		want = append(want, old[offset:]...)
		for _, capacity := range []int{len(old), len(old) + len(added)} {
			storage := make([]treeEntry, len(old), capacity)
			p := &pencodeProject{}
			run := func() {
				copy(storage, old)
				p.Entries = storage
				p.applyIndexEdits(edits, added[:inserts])
			}
			run()
			if !slices.Equal(p.Entries, want) {
				t.Fatalf("edits=%v capacity=%d got=%v want=%v", edits, capacity, p.Entries, want)
			}
			if capacity >= len(want) && testing.AllocsPerRun(50, run) != 0 {
				t.Fatal("delta allocated with spare row capacity")
			}
		}
	}
}

func TestTreeRemovalPatchesCachedRows(t *testing.T) {
	base := []treeEntry{
		{Path: "a", IsDir: true}, {Path: "a/b", IsDir: true, Depth: 1},
		{Path: "a/b/x", Depth: 2}, {Path: "a/b/y", Depth: 2},
		{Path: "a/c", IsDir: true, Depth: 1}, {Path: "a/c/z", Depth: 2}, {Path: "a/f", Depth: 1},
		{Path: "d", IsDir: true}, {Path: "d/f", Depth: 1}, {Path: "z"},
	}
	model := workspaceModel{}
	for _, edits := range [][]protocol.IndexEdit{
		{{Start: 3, Removed: 1}},
		{{Start: 2, Removed: 4}, {Start: 8, Removed: 1}},
		{{Start: 2, Removed: 1}, {Start: 3, Removed: 1}, {Start: 6, Removed: 1}},
		{{Start: 0, Removed: len(base)}},
	} {
		for _, expanded := range []map[string]bool{nil, {"a": true, "a/c": true}, {"a": true, "a/b": true, "a/c": true, "d": true}} {
			p := pencodeProject{Entries: slices.Clone(base), ExpandedDirs: expanded}
			want := pencodeProject{Entries: slices.Clone(base), ExpandedDirs: expanded}
			for _, edit := range slices.Backward(edits) {
				want.Entries = slices.Delete(want.Entries, edit.Start, edit.Start+edit.Removed)
			}
			p.visibleTreeRows(&model)
			p.applyIndexEdits(edits, nil)
			expected := want.visibleTreeRows(&model)
			if p.tree.built != p.tree.revision || !slices.Equal(p.tree.rows, expected) || !slices.Equal(p.Entries, want.Entries) {
				t.Fatalf("edits %v, rows %v want %v, entries %v want %v", edits, p.tree.rows, expected, p.Entries, want.Entries)
			}
		}
	}
}
