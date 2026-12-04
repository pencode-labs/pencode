package workbench

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/onix-engine/onix"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func TestSourceControlProjectActivationRefreshesHistory(t *testing.T) {
	for _, pending := range []bool{false, true} {
		name := "loaded-status"
		if pending {
			name = "pending-status"
		}
		t.Run(name, func(t *testing.T) {
			r := sourceTestRepository(t)
			sourceTestGit(t, r, "commit", "--allow-empty", "-m", "project history")
			current := &pencodeProject{Path: filepath.Join(r.Root, "other"), backend: r.Backend}
			next := &pencodeProject{Path: r.Root, backend: r.Backend}
			m := &workspaceModel{projects: []*pencodeProject{current, next}, backend: r.Backend, projectPath: current.Path}
			current.sourceControl.RefreshStarted = true
			m.bottom.active = pencodePanelSourceControl
			next.view.layout.panel = pencodePanelSourceControl
			s := &next.sourceControl
			t.Cleanup(s.stop)
			s.Snapshot.Repository = r
			m.refreshProjectSourceControl(next, true)
			select {
			case result := <-s.Done:
				if !result.StatusOnly || result.Snapshot == nil || len(result.Snapshot.Commits) != 0 {
					t.Fatal("inactive project did not load status without history")
				}
				s.Done <- result
			case <-time.After(5 * time.Second):
				t.Fatal("background status did not finish")
			}
			if !pending {
				m.pollSourceResult(s, next)
			}
			sourceTestGit(t, r, "switch", "-c", "activated")
			sourceTestWrite(t, r, "changed.txt", "new content")
			s.CommitMessage = "keep draft"
			m.activateProject(next)
			m.updateSourceControl(nil, nil)
			if s.Done == nil {
				t.Fatal("activating a project did not refresh its Git panel")
			}
			deadline := time.Now().Add(5 * time.Second)
			for s.Done != nil || s.RefreshPending {
				m.updateSourceControl(nil, nil)
				if time.Now().After(deadline) {
					t.Fatal("activation refresh did not finish")
				}
				time.Sleep(time.Millisecond)
			}
			if s.Notice != "" || s.Snapshot.Branch != "activated" || len(s.Snapshot.Commits) != 1 || len(s.Snapshot.Files) != 1 {
				t.Fatalf("activated project retained stale Git state: %+v, notice=%q", s.Snapshot, s.Notice)
			}
			if s.CommitMessage != "keep draft" {
				t.Fatal("activation refresh lost the commit draft")
			}
			m.renderSourceControl(&s.panelView)
			found := false
			for _, group := range s.panelView.groups[:s.panelView.used] {
				found = found || group.node.Text == "project history"
				if strings.HasPrefix(group.node.Text, "No commits yet") {
					t.Fatal("activated project rendered an empty history")
				}
			}
			if !found {
				t.Fatal("activated project did not render its commit history")
			}
			if allocations := testing.AllocsPerRun(100, func() {
				m.syncActiveProjectFields()
				m.updateSourceControl(nil, nil)
			}); allocations != 0 || s.Done != nil || s.RefreshPending {
				t.Fatalf("unchanged project started another refresh or allocated %g times", allocations)
			}
		})
	}
}

func TestSourceControlCloseChecksOnlyUnsavedEditsAndWrites(t *testing.T) {
	for _, name := range []string{"clean", "refresh", "query", "write", "completed-write", "sync", "completed-sync", "background-sync", "completed-background-sync", "clean-diff", "dirty-diff", "clean-merge", "dirty-merge"} {
		t.Run(name, func(t *testing.T) {
			project := &pencodeProject{Path: "/project"}
			m := &workspaceModel{projects: []*pencodeProject{project}, activeProjectIndex: 0, projectPath: project.Path}
			s := &project.sourceControl
			wantBlocked := false
			s.Snapshot.Repository.Root = project.Path
			switch name {
			case "refresh", "query", "write", "completed-write":
				s.Done = make(chan sourceResult, 1)
				s.JobKind = sourceQuery
				if name == "refresh" {
					s.JobKind = sourceRefresh
				}
				if name == "write" || name == "completed-write" {
					s.JobKind = sourceWrite
					wantBlocked = name == "write"
				}
				if strings.HasPrefix(name, "completed-") {
					s.Done <- sourceResult{}
				}
			case "sync", "completed-sync", "background-sync", "completed-background-sync":
				done := make(chan sourceResult, 1)
				root := project.Path
				if strings.Contains(name, "background") {
					root += "/child"
				}
				s.repositoryJobs = map[string]sourceRepositoryJob{root: {Done: done, Name: sourceRepositorySync}}
				wantBlocked = !strings.HasPrefix(name, "completed-")
				if !wantBlocked {
					done <- sourceResult{Message: "Changes synchronized"}
				}
			case "clean-diff", "dirty-diff", "clean-merge", "dirty-merge":
				kind := "changes"
				if strings.HasSuffix(name, "merge") {
					kind = "merge"
				}
				tab := &sourceTab{Kind: kind, Saved: "saved", Result: "saved"}
				if strings.HasPrefix(name, "dirty") {
					tab.Result = "edited"
					wantBlocked = true
				}
				s.Tabs = []*sourceTab{tab}
			}
			if got := m.sourceCloseBlocked(project); got != wantBlocked {
				t.Fatalf("close blocked=%v, want %v", got, wantBlocked)
			}
			if (s.Notice != "") != wantBlocked {
				t.Fatalf("unexpected close notice: %q", s.Notice)
			}
		})
	}
}

func TestSourceControlRefreshDoesNotSwallowActionsOrLateResults(t *testing.T) {
	m := &workspaceModel{}
	s := m.sourceState()
	t.Cleanup(s.stop)
	s.Context, s.Cancel = context.WithCancel(context.Background())
	refreshContext, cancel := context.WithCancel(s.Context)
	s.RefreshCancel = cancel
	s.JobKind, s.Done = sourceRefresh, make(chan sourceResult, 1)
	stale := s.Done
	m.sourceAction("sc-branches")
	if !s.BranchMenuOpen || s.Done != nil || refreshContext.Err() == nil || s.Context.Err() != nil {
		t.Fatal("background refresh swallowed a branch click or cancelled the project")
	}
	stale <- sourceResult{Err: context.Canceled}
	if m.pollSourceResult(s, nil) || s.Notice != "" {
		t.Fatal("cancelled background result was published")
	}
	m.sourceJob(sourceQuery, func() sourceResult { return sourceResult{Message: "fresh result"} })
	deadline := time.Now().Add(time.Second)
	for s.Done != nil && time.Now().Before(deadline) {
		m.pollSourceResult(s, nil)
		time.Sleep(time.Millisecond)
	}
	if s.Done != nil || m.status != "fresh result" || s.Notice != "" {
		t.Fatal("foreground query did not complete after cancelling a refresh")
	}
}

func TestSourceControlRefreshKeepsRepositoryContextAlive(t *testing.T) {
	m := &workspaceModel{}
	s := m.sourceState()
	t.Cleanup(s.stop)
	s.Context, s.Cancel = context.WithCancel(context.Background())
	ctx, cancel := context.WithCancel(s.Context)
	s.RefreshCancel = cancel
	s.Done = make(chan sourceResult, 1)
	s.Done <- sourceResult{Snapshot: &sourceSnapshot{Repository: sourceRepository{Root: "/repository", Context: ctx}}}
	if !m.pollSourceResult(s, nil) || ctx.Err() == nil || s.Snapshot.Repository.Context.Err() != nil {
		t.Fatal("refresh published a cancelled repository context")
	}
}

func TestSourceControlBackgroundRepositoryIndex(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	backend := newPencodeBackend(t)
	if _, err := backend.OpenWorkspace(ctx, root); err != nil {
		t.Fatal(err)
	}
	id, err := backend.OpenIndex(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	roots, err := backend.IndexRepositories(ctx, root, id)
	if err != nil || roots == nil || len(roots) != 0 {
		t.Fatalf("empty indexed workspace: %v, %v", roots, err)
	}
	p := &pencodeProject{Path: root, backend: backend, index: id, watch: &pencodeProjectWatch{}, treeRepositories: roots}
	m := &workspaceModel{projectPath: root, backend: backend, projects: []*pencodeProject{p}}
	s := &p.sourceControl
	t.Cleanup(s.stop)
	nested := filepath.ToSlash(filepath.Join(root, "nested"))
	sourceTestGit(t, sourceRepository{Root: root, Backend: backend}, "init", nested)

	// Hold watch delivery to distinguish an indexed refresh from a fresh walk.
	check := func(background bool, want ...string) {
		t.Helper()
		s.RepositoriesLoaded = false
		if background {
			s.RefreshPending = true
			m.updateSourceControl(nil, nil)
		} else {
			m.sourceAction("sc-repositories-refresh")
		}
		select {
		case result := <-s.Done:
			if result.Err != nil || result.Repositories == nil || !slices.Equal(result.Repositories, want) {
				t.Fatalf("repositories = %q, want %q, error %v, %s", result.Repositories, want, result.Err, result.RepositoryError)
			}
			s.Done <- result
			m.pollSourceResult(s, p)
		case <-time.After(5 * time.Second):
			t.Fatal("repository discovery did not complete")
		}
	}
	check(true)
	check(false, nested)
	p.watch.failed.Store(true)
	check(true, nested)
	p.watch.failed.Store(false)
	if err := backend.CloseIndex(ctx, id); err != nil {
		t.Fatal(err)
	}
	check(true, nested)
}

func TestSourceControlBackgroundStatusOutsideRepository(t *testing.T) {
	m := &workspaceModel{projectPath: t.TempDir(), backend: newPencodeBackend(t)}
	if _, err := m.backend.OpenWorkspace(t.Context(), m.projectPath); err != nil {
		t.Fatal(err)
	}
	s := m.sourceState()
	t.Cleanup(s.stop)
	if !m.updateSourceControl(nil, nil) || s.Done == nil {
		t.Fatal("closed panel did not start a background status refresh")
	}
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for s.Done != nil && time.Now().Before(deadline) {
			m.pollSourceResult(s, nil)
			time.Sleep(time.Millisecond)
		}
		if s.Done != nil {
			t.Fatal("status refresh did not finish")
		}
	}
	wait()
	if s.modal() || s.RepositoryError == "" || s.Snapshot.Repository.Root != "" {
		t.Fatal("background status refresh opened a Git error outside a repository")
	}
	checkPanel := func() {
		t.Helper()
		m.renderSourceControl(&s.panelView)
		found := false
		for _, group := range s.panelView.groups[:s.panelView.used] {
			found = found || group.node.Text == "当前文件夹未检测到 Git 仓库。"
			if group.node.Text == "No changes" || strings.HasPrefix(group.node.Text, "No commits yet") {
				t.Fatal("non-repository displayed repository empty states")
			}
		}
		if !found || s.modal() || slices.Contains(s.panelView.clicks, "sc-create-commit") {
			t.Fatal("repository error was not shown inline without commit controls")
		}
		for _, group := range s.toolsView.groups[:s.toolsView.used] {
			if group.node.Tag != "button" {
				continue
			}
			id, disabled := "", false
			for _, attr := range group.attrs {
				if attr.Name == "id" {
					id = attr.Value
				}
				disabled = disabled || attr.Name == "disabled"
			}
			if disabled != (id != "sc-refresh" && id != "sc-panel-close") {
				t.Fatalf("unexpected toolbar availability: %s disabled=%v", id, disabled)
			}
		}
		if allocations := testing.AllocsPerRun(100, func() {
			m.renderSourceControl(&s.panelView)
		}); allocations != 0 {
			t.Fatalf("unchanged repository error view allocated %g times", allocations)
		}
	}
	m.sourceAction("sc-toggle")
	wait()
	checkPanel()
	checkRefreshButtons := func(active string) {
		t.Helper()
		m.renderSourceControl(&s.panelView)
		for _, button := range []struct {
			view *sourceVNodeView
			id   string
		}{
			{&s.repositoryView, "sc-repositories-refresh"},
			{&s.toolsView, "sc-refresh"},
		} {
			index := slices.IndexFunc(button.view.groups[:button.view.used], func(group sourceVNodeGroup) bool {
				return slices.Contains(group.attrs, htmlui.VNodeAttribute{Name: "id", Value: button.id})
			})
			if index < 0 {
				t.Fatalf("missing refresh button %s", button.id)
			}
			node := button.view.groups[index].node
			busy := slices.Contains(node.Attributes, htmlui.VNodeAttribute{Name: "aria-busy", Value: "true"})
			spinning := slices.Contains(node.Children[0].Attributes, htmlui.VNodeAttribute{Name: "class", Value: "sc-icon sc-sync-spinning"})
			if want := active == button.id; busy != want || spinning != want {
				t.Fatalf("%s: busy=%v, spinning=%v, want both %v", button.id, busy, spinning, want)
			}
		}
	}
	checkRefreshButtons("")
	m.sourceAction("sc-refresh")
	checkRefreshButtons("sc-refresh")
	wait()
	checkRefreshButtons("")
	checkPanel()
	r := sourceRepository{Root: m.projectPath, Backend: m.backend}
	sourceTestGit(t, r, "init", "-b", "main")
	if !slices.Contains(s.repositoryView.clicks, "sc-repositories-refresh") {
		t.Fatal("missing repository list refresh button")
	}
	m.sourceAction("sc-repositories-refresh")
	checkRefreshButtons("sc-repositories-refresh")
	wait()
	checkRefreshButtons("")
	if s.RepositoryError != "" || s.modal() || s.Snapshot.Repository.Root == "" || !slices.Contains(s.panelView.clicks, "sc-create-commit") {
		t.Fatal("initializing a repository did not restore the source control panel")
	}
	sourceTestWrite(t, r, "file.txt", "content")
	m.sourceAction("sc-refresh")
	checkRefreshButtons("sc-refresh")
	wait()
	checkRefreshButtons("")
	if len(s.Snapshot.Files) == 0 {
		t.Fatal("repository changes were not loaded")
	}
	m.refreshSourceControl()
	checkRefreshButtons("")
	wait()
	m.sourceAction("sc-refresh")
	checkRefreshButtons("sc-refresh")
	m.sourceAction("sc-repositories-refresh")
	checkRefreshButtons("sc-repositories-refresh")
	wait()
	checkRefreshButtons("")
	if err := os.Rename(filepath.Join(r.Root, ".git"), filepath.Join(r.Root, "git-backup")); err != nil {
		t.Fatal(err)
	}
	m.sourceAction("sc-repositories-refresh")
	checkRefreshButtons("sc-repositories-refresh")
	wait()
	checkRefreshButtons("")
	checkPanel()
	if len(s.Repositories) != 0 || len(s.Snapshot.Files) != 0 || s.Snapshot.Repository.Root != "" {
		t.Fatal("repository detection failure retained stale repository state")
	}
}

func TestSourceControlRefreshLeavesDiffEditorWritable(t *testing.T) {
	r := sourceTestRepository(t)
	name := "resources/main.go"
	sourceTestWrite(t, r, name, "package demo\n")
	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", name)
	app, m, _, _ := languageInteractionFixture(t)
	m.languages = nil
	s := m.sourceState()
	tab := &sourceTab{Key: "changes::" + name, Path: name, Kind: "changes", Result: "package demo\n", Saved: "package demo\n"}
	s.Snapshot.Repository = r
	s.Tabs, s.Active = []*sourceTab{tab}, tab.Key
	s.RefreshStarted, s.RefreshPending = true, false
	s.Done, s.JobKind = make(chan sourceResult, 1), sourceRefresh
	m.sourceChanged()
	languageInteractionStep(t, app)
	m.bindSourceDiffControls(m.fontResources)
	control, ok := m.fontResources.HTMLControl(m.surface, "sc-code-right-input")
	binding, bound := m.fontResources.Get[engineui.TextField](control)
	if !ok || !bound || binding.Text().String() != tab.Result {
		t.Fatal("background refresh hid the diff input")
	}
	if binding, ok := m.fontResources.Get[htmlui.Control](control); !ok || binding.ReadOnly {
		t.Fatal("background refresh made the diff input read only")
	}
}

func TestSourceControlPublishesBackgroundResultWithoutInput(t *testing.T) {
	r := sourceTestRepository(t)
	sourceTestWrite(t, r, "resources/main.go", "package demo\n")
	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", "resources/main.go")
	app, m, _, _ := languageInteractionFixture(t)
	m.languages = nil
	m.sourceAction("sc-toggle")
	sourceWait(t, app, m)
	app.SetRenderMode(onix.RenderOnDemand)
	app.SetIdleEnabled(true)
	s := m.sourceState()
	next := s.Snapshot
	next.Branch = "fresh"
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	woken := make(chan struct{}, 1)
	wakeAt := m.app.WakeAt
	m.app.WakeAt = func(deadline time.Time) {
		wakeAt(deadline)
		if !deadline.After(time.Now()) {
			select {
			case woken <- struct{}{}:
			default:
			}
		}
	}
	m.sourceJob(sourceQuery, func() sourceResult {
		<-release
		return sourceResult{Snapshot: &next}
	})
	for range 3 {
		languageInteractionStep(t, app)
	}
	unblock()
	select {
	case <-woken:
	case <-time.After(time.Second):
		t.Fatal("Git completion did not wake the idle app")
	}
	for range 3 {
		languageInteractionStep(t, app)
	}
	for _, access := range m.fontResources.Query[scene.Text2D]() {
		if strings.Contains(access.Get().Text().String(), next.Branch) {
			return
		}
	}
	t.Fatalf("Git completion did not publish the new branch label without user input: branch=%q pending=%v revision=%d panel=%q", s.Snapshot.Branch, s.Done != nil, s.RenderRevision, s.panelKey.Repositories.Branch)
}
