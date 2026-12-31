package workbench

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	engineui "github.com/onix-engine/onix/ui"
	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/connection"
)

func settleExternalPaths(t *testing.T, s *Session, m *workspaceModel) {
	t.Helper()
	for len(s.externalPaths) != 0 || s.externalJob != nil {
		s.pollExternalPaths(m)
		_ = awaitFileIO(t, m)
		if s.externalJob != nil && s.externalJob.finished {
			s.externalJob = nil
		}
	}
}

func externalTestSession(t *testing.T) (*Session, *workspaceModel) {
	t.Helper()
	backend := newPencodeBackend(t)
	s := newSession(backend, "", "", nil)
	m := &workspaceModel{backend: backend, session: s, activeProjectIndex: -1}
	t.Cleanup(func() {
		m.stopFileIO()
		for _, p := range m.projects {
			p.stopScan()
			p.stopWatch()
			for _, f := range p.Files {
				f.closeDocument()
			}
		}
	})
	return s, m
}

func TestExternalPathsMultipleFilesAndDirectories(t *testing.T) {
	s, m := externalTestSession(t)
	root := t.TempDir()
	for _, name := range []string{"中文 空格.go", "--second.md", "nested/third.txt"} {
		resourceTestWrite(t, &pencodeProject{Path: root}, name, name)
	}
	// Queue before a foreground view exists, as happens during a Finder launch.
	s.OpenPaths(root, filepath.Join(root, "中文 空格.go"), filepath.Join(root, "--second.md"), filepath.Join(root, "nested", "third.txt"))
	settleExternalPaths(t, s, m)
	if len(m.projects) != 1 || m.screen != pencodeWorkspace {
		t.Fatalf("expected one workspace: projects=%d screen=%d", len(m.projects), m.screen)
	}
	p := m.activeProjectState()
	if !slices.Equal(p.Tabs, []string{"中文 空格.go", "--second.md", "nested/third.txt"}) || p.ActivePath != "nested/third.txt" {
		t.Fatalf("dropped files were cancelled, reordered or opened outside the existing root: %v, %s", p.Tabs, p.ActivePath)
	}
	for name, f := range p.Files {
		if f.Preview || f.content() != name {
			t.Fatalf("file %s is not a pinned, loaded tab: %+v", name, f)
		}
	}
}

func TestExternalFilesDoNotRememberParentProjects(t *testing.T) {
	s, m := externalTestSession(t)
	s.recentProjects = LoadRecentProjects(t.TempDir())
	root, other := t.TempDir(), t.TempDir()
	resourceTestWrite(t, &pencodeProject{Path: root}, "file.txt", "text")
	resourceTestWrite(t, &pencodeProject{Path: other}, "other.txt", "other")
	s.OpenPaths(filepath.Join(root, "file.txt"), filepath.Join(other, "other.txt"))
	settleExternalPaths(t, s, m)
	if s.recentProjects.count != 0 {
		t.Fatal("opening files remembered their parent directories as projects")
	}
	m.discardProject(m.activeProjectState())
	if h := LoadRecentProjects(filepath.Dir(s.recentProjects.file)); h.count != 0 {
		t.Fatal("a closed file's parent directory reappeared after reloading history")
	}
	// Explicitly opening the same directory must still record the project.
	s.OpenPaths(root)
	settleExternalPaths(t, s, m)
	if err := loadProjectAndWait(t, m, other); err != nil {
		t.Fatal(err)
	}
	s.OpenPaths(filepath.Join(root, "file.txt"))
	settleExternalPaths(t, s, m)
	for len(m.projects) != 0 {
		m.discardProject(m.projects[len(m.projects)-1])
	}
	h := LoadRecentProjects(filepath.Dir(s.recentProjects.file))
	if h.count != 2 || h.entries[0].Path != other || h.entries[1].Path != root {
		t.Fatal("file opens changed persisted project history or explicit folder opens were lost")
	}
}

func TestExternalPathsReuseDirtyPreviewAndContinueAfterFailure(t *testing.T) {
	s, m := externalTestSession(t)
	root := t.TempDir()
	resourceTestWrite(t, &pencodeProject{Path: root}, "first.txt", "disk")
	resourceTestWrite(t, &pencodeProject{Path: root}, "second.txt", "second")
	s.OpenPaths(filepath.Join(root, "first.txt"))
	settleExternalPaths(t, s, m)
	p, f := m.activeProjectState(), m.activeFile()
	f.Preview, p.PreviewPath = true, f.Path
	m.updateActiveContent("unsaved")
	if err := os.Remove(filepath.Join(root, "first.txt")); err != nil {
		t.Fatal(err)
	}
	s.OpenPaths(filepath.Join(root, "missing.txt"), filepath.Join(root, "second.txt"), filepath.Join(root, "first.txt"))
	settleExternalPaths(t, s, m)
	if len(m.projects) != 1 || len(p.Tabs) != 2 || m.activeFile() != f || !f.Dirty || f.content() != "unsaved" || f.Preview || p.PreviewPath != "" {
		t.Fatal("reopening an external file replaced or failed to select its unsaved tab")
	}
}

func TestExternalPathsDifferentDirectoriesAndSymlink(t *testing.T) {
	s, m := externalTestSession(t)
	a, b := t.TempDir(), t.TempDir()
	resourceTestWrite(t, &pencodeProject{Path: a}, "a.txt", "a")
	resourceTestWrite(t, &pencodeProject{Path: b}, "b.txt", "b")
	s.OpenPaths(filepath.Join(a, "a.txt"), filepath.Join(b, "b.txt"))
	settleExternalPaths(t, s, m)
	if len(m.projects) != 1 || len(m.tabs) != 2 || m.activeFile().content() != "b" {
		t.Fatal("files from different directories did not share the standalone tab strip")
	}
	link := filepath.Join(t.TempDir(), "alias.txt")
	if err := os.Symlink(filepath.Join(a, "a.txt"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	s.OpenPaths(link)
	settleExternalPaths(t, s, m)
	if len(m.projects) != 1 || m.activeFile().content() != "a" || len(m.tabs) != 2 {
		t.Fatal("symlink did not resolve to the existing document")
	}
}

func TestExternalPathsIdleDoesNotAllocate(t *testing.T) {
	s := &Session{}
	m := &workspaceModel{}
	if got := testing.AllocsPerRun(100, func() { s.pollExternalPaths(m) }); got != 0 {
		t.Fatalf("idle external file handling allocated %g objects", got)
	}
}

func TestExternalFileDragPreviewsDropFolder(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	s, p := m.session, m.activeProjectState()
	app.AddInputHandler(input.PhaseGlobal, s.HandleFileDrop)
	resourceTestWrite(t, p, "docs/images/keep.txt", "keep")
	m.startProjectScan(p, treeScanDisk)
	waitPencodeProjectScan(t, p, func() { languageInteractionStep(t, app) })
	p.ExpandedDirs = map[string]bool{"docs": true, "docs/images": false}
	p.tree.revision++
	m.setZoom(m.fontResources, 150)
	languageInteractionStep(t, app)
	row := func(name string) string { return m.projectTreeRowID(p, name) }
	hover := func(ref, folder string) {
		t.Helper()
		x, y := fileDragPoint(t, m, ref)
		s.HandleFileDrag(x, y, true)
		languageInteractionStep(t, app)
		if folder == "-" {
			checkFileDragPreview(t, m, "")
			if m.fileDrag.active || !m.fileDrag.expandAt.IsZero() {
				t.Fatalf("stale drag over %s: %+v", ref, m.fileDrag)
			}
			return
		}
		if !m.fileDrag.isTarget(p, folder) || !m.fileDrag.positioned || len(s.treeDrops) != 0 {
			t.Fatalf("wrong preview for %s: %+v", ref, m.fileDrag)
		}
		preview, _ := m.fontResources.HTMLNode(m.surface, "file-drag-preview")
		html, _ := preview.Serialize()
		name := p.Name
		if folder != "" {
			name = filepath.Base(folder)
			target, _ := m.fontResources.HTMLNode(m.surface, row(folder))
			class, _ := target.Attribute("class")
			if !strings.Contains(class, "drop-target") {
				t.Fatalf("folder %s was not highlighted: %s", folder, class)
			}
		}
		checkFileDragDestination(t, m, name)
		if folder == "docs/images" && !strings.Contains(html, ">docs/</span>") {
			t.Fatalf("missing preview for %s: %s", folder, html)
		}
	}
	hover(row("docs/images"), "docs/images")
	if m.fileDrag.expandAt.IsZero() {
		t.Fatal("missing hover expansion")
	}
	hover("sidebar-actions", "-")
	hover(row("docs/images"), "docs/images")
	m.fileDrag.expandAt = time.Now().Add(-time.Second)
	languageInteractionStep(t, app)
	hover(row("docs/images/keep.txt"), "docs/images")
	x, y := fileDragPoint(t, m, row("docs/images/keep.txt"))
	dx := 1.0
	if n := testing.AllocsPerRun(100, func() {
		s.HandleFileDrag(x+dx, y, true)
		dx = -dx
	}); n != 0 {
		t.Fatalf("moving external drag allocated %g times", n)
	}
	hover("editor-body", "-")
	hover(row("main.go"), "")
	s.HandleFileDrag(0, 0, false)
	languageInteractionStep(t, app)
	checkFileDragPreview(t, m, "")
	hover(row("docs/images/keep.txt"), "docs/images")
	source := &pencodeProject{Path: t.TempDir()}
	resourceTestWrite(t, source, "drop.txt", "drop")
	state.Enqueue(input.Event{Kind: input.EventFilesDropped, File: filepath.Join(source.Path, "drop.txt"), X: x, Y: y})
	languageInteractionStep(t, app)
	checkFileDragPreview(t, m, "")
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(p.Path, "docs/images/drop.txt")); err != nil || string(data) != "drop" {
		t.Fatalf("drop missed the previewed folder: %q, %v", data, err)
	}
}

func TestExternalDropCopiesIntoTree(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	app.AddInputHandler(input.PhaseGlobal, m.session.HandleFileDrop)
	p := m.activeProjectState()
	resourceTestWrite(t, p, "target/keep.txt", "keep")
	m.startProjectScan(p, treeScanDisk)
	waitPencodeProjectScan(t, p, func() { languageInteractionStep(t, app) })
	m.setZoom(m.fontResources, 150)
	languageInteractionStep(t, app)
	before := m.activeFile()
	source := &pencodeProject{Path: t.TempDir()}
	drop := func(ref string, names ...string) {
		t.Helper()
		x, y := fileDragPoint(t, m, ref)
		for _, name := range names {
			state.Enqueue(input.Event{Kind: input.EventFilesDropped, File: filepath.Join(source.Path, name), X: x, Y: y})
		}
		languageInteractionStep(t, app)
		if err := awaitFileIO(t, m); err != nil {
			t.Fatal(err)
		}
		waitPencodeProjectScan(t, p, func() { languageInteractionStep(t, app) })
		languageInteractionStep(t, app)
		if m.activeFile() != before || len(m.projects) != 1 || len(m.session.externalPaths) != 0 {
			t.Fatal("tree drop opened a tab or project")
		}
	}
	for _, name := range []string{"中文 note.txt", "folder/nested/child.txt", "other.txt"} {
		resourceTestWrite(t, source, name, name)
	}
	drop(treeRowID(p.Path), "中文 note.txt", "folder")
	drop(m.projectTreeRowID(p, "target"), "folder")
	drop(m.projectTreeRowID(p, "target/keep.txt"), "other.txt")
	for _, name := range []string{"中文 note.txt", "folder/nested/child.txt", "target/folder/nested/child.txt", "target/other.txt"} {
		original := strings.TrimPrefix(name, "target/")
		for _, path := range []string{filepath.Join(p.Path, name), filepath.Join(source.Path, original)} {
			if data, err := os.ReadFile(path); err != nil || string(data) != original {
				t.Fatalf("copy %s: %q, %v", path, data, err)
			}
		}
	}
}

func TestRemoteTreeDropUploadsInsteadOfOpeningLocalWindow(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	s, p := m.session, m.activeProjectState()
	s.ConfigureConnection(nil, connection.Profile{})
	s.connection.workspaceProfile.SSH.Host = "remote"
	app.AddInputHandler(input.PhaseGlobal, s.HandleFileDrop)
	var opened []string
	s.SetWindowOpener(func(paths []string, _ connection.Profile) error {
		opened = append(opened, paths...)
		return nil
	})
	resourceTestWrite(t, p, "images/keep.png", "keep")
	m.startProjectScan(p, treeScanDisk)
	waitPencodeProjectScan(t, p, func() { languageInteractionStep(t, app) })
	m.setZoom(m.fontResources, 150)
	languageInteractionStep(t, app)
	before := m.activeFile()
	source := &pencodeProject{Path: t.TempDir()}
	x, y := fileDragPoint(t, m, m.projectTreeRowID(p, "images"))
	for _, name := range []string{"截图.png", "nested/file"} {
		resourceTestWrite(t, source, name, name+"\x00\xff")
		item, _, _ := strings.Cut(name, "/")
		state.Enqueue(input.Event{Kind: input.EventFilesDropped, File: filepath.Join(source.Path, item), X: x, Y: y})
	}
	languageInteractionStep(t, app)
	if s.externalJob == nil || !s.externalJob.upload || len(s.externalJob.imports) != 2 {
		t.Fatal("remote drop did not queue a single upload batch")
	}
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"截图.png", "nested/file"} {
		got, err := os.ReadFile(filepath.Join(p.Path, "images", name))
		if err != nil || string(got) != name+"\x00\xff" {
			t.Fatalf("uploaded %s: %q, %v", name, got, err)
		}
	}
	if m.activeFile() != before || len(opened) != 0 || len(s.externalPaths) != 0 {
		t.Fatal("tree drop opened a tab or local window")
	}
	x, y = fileDragPoint(t, m, "editor-body")
	filename := filepath.Join(source.Path, "截图.png")
	state.Enqueue(input.Event{Kind: input.EventFilesDropped, File: filename, X: x, Y: y})
	languageInteractionStep(t, app)
	if !slices.Equal(opened, []string{filename}) {
		t.Fatalf("remote editor drop did not open a local window: %v", opened)
	}
}

func TestBrowserTreeDropResumesMatchingFilesAfterConflict(t *testing.T) {
	app, m, _, _ := languageInteractionFixture(t)
	p := m.activeProjectState()
	resourceTestWrite(t, p, "second", "old")
	x, y := fileDragPoint(t, m, treeRowID(p.Path))
	for _, name := range []string{"first", "second", "third"} {
		if !m.session.queueTreeDrop(x, y, name, browserUpload{write: func(u *client.Upload) error {
			return u.Add("", 0644, int64(len(name)), strings.NewReader(name))
		}}) {
			t.Fatal("drop missed the root")
		}
	}
	languageInteractionStep(t, app)
	if err := awaitFileIO(t, m); err == nil || m.fileContext.dialog != "overwrite" {
		t.Fatal("missing conflict", err)
	}
	if err := fileDialogAndWait(t, m); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "second", "third"} {
		if got, err := os.ReadFile(filepath.Join(p.Path, name)); err != nil || string(got) != name {
			t.Fatalf("uploaded %s: %q, %v", name, got, err)
		}
	}
}

func TestExternalTreeDropsWaitForOverwrite(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	app.AddInputHandler(input.PhaseGlobal, m.session.HandleFileDrop)
	p := m.activeProjectState()
	resourceTestWrite(t, p, "note.txt", "saved")
	resourceTestWrite(t, p, "target/keep.txt", "keep")
	m.startProjectScan(p, treeScanDisk)
	waitPencodeProjectScan(t, p, func() { languageInteractionStep(t, app) })
	source := &pencodeProject{Path: t.TempDir()}
	resourceTestWrite(t, source, "note.txt", "external")
	for _, ref := range []string{treeRowID(p.Path), m.projectTreeRowID(p, "target")} {
		x, y := fileDragPoint(t, m, ref)
		state.Enqueue(input.Event{Kind: input.EventFilesDropped, File: filepath.Join(source.Path, "note.txt"), X: x, Y: y})
	}
	deadline := time.Now().Add(5 * time.Second)
	for m.fileContext.dialog != "overwrite" {
		languageInteractionStep(t, app)
		if time.Now().After(deadline) {
			t.Fatal("first drop did not ask for confirmation")
		}
	}
	for range 2 {
		languageInteractionStep(t, app)
	}
	if len(m.session.treeDrops) != 1 {
		t.Fatal("second drop advanced before the overwrite decision")
	}
	editorContextClick(t, app, m, state, "file-dialog-cancel")
	languageInteractionStep(t, app)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"note.txt": "saved", "target/note.txt": "external"} {
		if data, err := os.ReadFile(filepath.Join(p.Path, name)); err != nil || string(data) != want {
			t.Fatalf("drop %s: %q, %v", name, data, err)
		}
	}
}

func TestExternalPathsNativeDropUpdatesEditor(t *testing.T) {
	app, s := newPencodeTestApp(t)
	app.AddInputHandler(input.PhaseGlobal, s.HandleFileDrop)
	m := s.active.model
	p := m.activeProjectState()
	resourceTestWrite(t, p, "dropped.txt", "dropped content")
	state, _ := app.World.GetResource[*input.State]()
	x, y := fileDragPoint(t, m, "editor-body")
	state.Enqueue(input.Event{Kind: input.EventFilesDropped, File: filepath.Join(p.Path, "dropped.txt"), X: x, Y: y})
	deadline := time.Now().Add(5 * time.Second)
	for m.activePath != "dropped.txt" {
		languageInteractionStep(t, app)
		if time.Now().After(deadline) {
			t.Fatal("native drop did not open the file")
		}
		time.Sleep(time.Millisecond)
	}
	languageInteractionStep(t, app)
	f := m.activeFile()
	m.updateActiveContent("unsaved dropped content")
	// Reopen the original tab, then drop the cached unsaved file again. Both
	// selection and native textarea value must change in the same frame.
	m.selectProjectTab(p, p.Tabs[0])
	state.Enqueue(input.Event{Kind: input.EventFilesDropped, File: filepath.Join(p.Path, "dropped.txt")})
	languageInteractionStep(t, app)
	field := m.fontResources.Ref[engineui.TextField](m.editor.control)
	if m.activeFile() != f || !f.Dirty || field == nil || field.Text().String() != "unsaved dropped content" {
		t.Fatalf("cached drop did not update the native editor: file=%p want=%p field=%+v", m.activeFile(), f, field)
	}
}

func TestDroppedFileTabsStayInTheirProject(t *testing.T) {
	for _, scope := range []string{"outside", "other-project"} {
		t.Run(scope, func(t *testing.T) {
			app, m, _, state := languageInteractionFixture(t)
			m.languages = nil
			app.AddInputHandler(input.PhaseGlobal, m.session.HandleFileDrop)
			other, originalFile := m.activeProjectState(), m.activeFile()
			if err := loadProjectAndWait(t, m, t.TempDir()); err != nil {
				t.Fatal(err)
			}
			owner := m.activeProjectState()
			root := t.TempDir()
			if scope == "other-project" {
				root = other.Path
			}
			const name = "dropped.txt"
			resourceTestWrite(t, &pencodeProject{Path: root}, name, "original")
			filename := LocalOpenPath(filepath.Join(root, name))
			key := filepath.ToSlash(filename)
			state.Enqueue(input.Event{Kind: input.EventFilesDropped, File: filename})
			deadline := time.Now().Add(5 * time.Second)
			for m.activePath != key {
				languageInteractionStep(t, app)
				if time.Now().After(deadline) {
					t.Fatal("native drop did not open the file")
				}
				time.Sleep(time.Millisecond)
			}
			dropped := m.activeFile()
			if m.activeProjectState() != owner || len(m.projects) != 2 || m.revealProject != nil {
				t.Fatal("drop selected the wrong project")
			}
			m.updateActiveContent("unsaved")
			languageInteractionStep(t, app)

			droppedCloseID := "file-tab-close:" + owner.Path + ":" + key
			originalCloseID := "file-tab-close:" + other.Path + ":" + originalFile.Path
			editorContextBounds(t, m, droppedCloseID)
			editorContextClick(t, app, m, state, "project-tab-select:"+other.Path)
			editorContextBounds(t, m, originalCloseID)
			if _, mounted := m.fontResources.HTMLNode(m.surface, droppedCloseID); mounted || m.activeFile() != originalFile {
				t.Fatal("switching projects leaked the dropped tab or changed the other project's selection")
			}

			editorContextClick(t, app, m, state, "project-tab-select:"+owner.Path)
			editorContextBounds(t, m, droppedCloseID)
			if _, mounted := m.fontResources.HTMLNode(m.surface, originalCloseID); mounted || m.activeFile() != dropped || !dropped.Dirty || m.activeContent() != "unsaved" {
				t.Fatal("switching back leaked the other project's tab or lost the dropped file's edit")
			}
		})
	}
}

func TestExternalPathsLauncherDropEntersWorkspace(t *testing.T) {
	app, s := newPencodeTestLauncher(t)
	app.AddInputHandler(input.PhaseGlobal, s.HandleFileDrop)
	root := t.TempDir()
	for _, name := range []string{"first.txt", "second.txt"} {
		resourceTestWrite(t, &pencodeProject{Path: root}, name, name)
	}
	state, _ := app.World.GetResource[*input.State]()
	state.Enqueue(input.Event{Kind: input.EventFilesDropped, File: filepath.Join(root, "first.txt")})
	state.Enqueue(input.Event{Kind: input.EventFilesDropped, File: filepath.Join(root, "second.txt")})
	deadline := time.Now().Add(5 * time.Second)
	for {
		languageInteractionStep(t, app)
		m := s.active.model
		if s.active.screen == pencodeWorkspace && m.activePath == "second.txt" {
			if !slices.Equal(m.activeProjectState().Tabs, []string{"first.txt", "second.txt"}) {
				t.Fatal("scene switch lost a dropped file")
			}
			languageInteractionStep(t, app)
			for _, ref := range []string{"project-tabs", "active-project-tab", "sidebar", "sidebar-resize", "activity-bar"} {
				node, _ := m.fontResources.HTMLNode(m.surface, ref)
				if _, visible := node.Bounds(); visible {
					t.Fatalf("%s still occupies layout in a standalone file workspace", ref)
				}
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("launcher drop did not enter the workspace")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestExternalPathsRemoteConnectionNeverSubmitsLocalIO(t *testing.T) {
	s, m := externalTestSession(t)
	s.ConfigureConnection(nil, connection.Profile{})
	s.connection.workspaceProfile = connection.Profile{Directory: "/remote"}
	s.connection.workspaceProfile.SSH.Host = "remote"
	// A NUL cannot be passed to a process, so this checks failed local-window
	// dispatch without launching a second GUI or replacing the remote backend.
	s.OpenPaths("invalid\x00path")
	if !s.pollExternalPaths(m) || m.fileIO != nil || len(s.externalPaths) != 0 || m.status == "" || s.connection.workspaceProfile.SSH.Host != "remote" {
		t.Fatal("a local drop used or replaced the remote connection")
	}
}

func TestExternalFileKeepsParentClosed(t *testing.T) {
	s, m := externalTestSession(t)
	root := t.TempDir()
	resourceTestWrite(t, &pencodeProject{Path: root}, "file.txt", "text")
	s.OpenPaths(filepath.Join(root, "file.txt"))
	settleExternalPaths(t, s, m)
	p, f := m.activeProjectState(), m.activeFile()
	if !p.Loose || !m.sidebarHidden() || p.scan != nil || p.watch != nil || len(p.Entries) != 0 || m.revealProject != nil {
		t.Fatal("file open loaded or revealed its parent directory")
	}
	m.updateActiveContent("unsaved")
	s.OpenPaths(root)
	settleExternalPaths(t, s, m)
	if m.activeProjectState() != p || p.Loose || m.sidebarHidden() || p.scan == nil || p.watch == nil || m.activeFile() != f || !f.Dirty || f.content() != "unsaved" {
		t.Fatal("explicit directory open did not promote the existing editing workspace")
	}
}

func TestStandaloneFilesWithMatchingNames(t *testing.T) {
	s, m := externalTestSession(t)
	for _, content := range []string{"first", "second"} {
		root := t.TempDir()
		resourceTestWrite(t, &pencodeProject{Path: root}, "same.txt", content)
		s.OpenPaths(filepath.Join(root, "same.txt"))
	}
	settleExternalPaths(t, s, m)
	p := m.activeProjectState()
	if len(m.projects) != 1 || !p.Loose || len(p.Tabs) != 2 {
		t.Fatalf("expected two standalone file tabs, got %v", p.Tabs)
	}
	for i, content := range []string{"first", "second"} {
		m.selectProjectTab(p, p.Tabs[i])
		if m.activeContent() != content || m.activeFile().Name != "same.txt" {
			t.Fatalf("tab %d has wrong file: %q, %q", i, m.activePath, m.activeContent())
		}
	}
}
