package workbench

import (
	"fmt"
	"net/url"
	"path/filepath"
	"testing"
	"time"
)

func TestGitHistoryTreeMenuAndModeSwitch(t *testing.T) {
	r := sourceTestRepository(t)
	sourceTestWrite(t, r, "main.go", "package main\n")
	sourceTestGit(t, r, "add", "main.go")
	sourceTestGit(t, r, "commit", "-m", "outer")
	const name = "nested/src/main.go"
	sourceTestWrite(t, r, name, "package before\n")
	sourceTestWrite(t, r, "nested/other.go", "package other\n")
	sourceTestGit(t, r, "-C", "nested", "init", "-b", "main")
	sourceTestGit(t, r, "-C", "nested", "add", ".")
	sourceTestGit(t, r, "-C", "nested", "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--no-gpg-sign", "-m", "before")
	sourceTestWrite(t, r, name, "package after\n")
	sourceTestGit(t, r, "-C", "nested", "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--no-gpg-sign", "-am", "after")

	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", name)
	app, m, _, state := languageInteractionFixture(t)
	p := m.activeProjectState()
	s := &p.sourceControl
	h := &s.history

	waitHistory := func() {
		t.Helper()
		if err := awaitFileIO(t, m); err != nil {
			t.Fatal(err)
		}
		m.sourceChanged()
		languageInteractionStep(t, app)
		if h.err != "" {
			t.Fatal(h.err)
		}
	}
	fileContextRightClick(t, app, m, state, m.projectTreeRowID(p, name))
	editorContextClick(t, app, m, state, "file-context-git-history")
	waitHistory()
	if !h.expanded || h.scope != name || h.git == nil || len(h.git.commits) != 2 {
		t.Fatalf("file Git history: %+v", h)
	}
	sourceWait(t, app, m)
	fileContextRightClick(t, app, m, state, h.git.commits[0].id)
	editorContextClick(t, app, m, state, "sc-op:code-graph")
	graph := s.activeTab()
	if graph == nil || graph.graph == nil || graph.Root != h.git.query.root || gitHistoryOpenPrefix+graph.Revision != h.git.commits[0].id || h.menu {
		t.Fatal("Git history graph did not target the nested repository")
	}
	editorContextClick(t, app, m, state, "sc-close-tab:"+graph.Key)
	editorContextClick(t, app, m, state, h.git.commits[0].id)
	sourceWait(t, app, m)
	tab := s.activeTab()
	if tab == nil || tab.Local != "package before\n" || tab.Incoming != "package after\n" || tab.editable() ||
		m.editorTabPath(pencodeEditorTab{source: tab}) != filepath.Join(p.Path, filepath.FromSlash(name)) {
		t.Fatalf("file Git comparison: %+v", tab)
	}

	editorContextClick(t, app, m, state, "sc-local-mode")
	waitHistory()
	if h.scope != name || h.git != nil {
		t.Fatalf("local history after switching modes: %+v", h)
	}
	editorContextClick(t, app, m, state, "sc-local-git-mode")
	waitHistory()
	if h.scope != name || h.git == nil || len(h.git.commits) != 2 {
		t.Fatalf("Git history after switching back: %+v", h)
	}

	const folder = "nested/src"
	fileContextRightClick(t, app, m, state, m.projectTreeRowID(p, folder))
	editorContextClick(t, app, m, state, "file-context-git-history")
	waitHistory()
	if h.scope != folder || !h.directory || h.git == nil || len(h.git.commits) != 2 {
		t.Fatalf("folder Git history: %+v", h)
	}
	commitID := h.git.commits[1].id
	editorContextClick(t, app, m, state, commitID)
	waitHistory()
	if len(h.git.files) != 1 || h.git.files[0].Path != "src/main.go" {
		t.Fatalf("folder commit files: %+v", h.git.files)
	}
	fileID := commitID + ":" + url.PathEscape(h.git.files[0].Path)
	editorContextClick(t, app, m, state, commitID)
	languageInteractionStep(t, app)
	if _, visible := m.fontResources.HTMLNode(m.surface, fileID); visible || h.git.selected != "" || h.loading != nil {
		t.Fatal("clicking the expanded commit did not collapse its files")
	}
	editorContextClick(t, app, m, state, commitID)
	waitHistory()
	editorContextClick(t, app, m, state, fileID)
	sourceWait(t, app, m)
	if tab := s.activeTab(); tab == nil || tab.Local != "" || tab.Incoming != "package before\n" {
		t.Fatalf("folder Git comparison: %+v", tab)
	}

	otherID := h.git.commits[0].id
	now := time.Now()
	m.sourceClick(otherID, now)
	loading := h.loading
	if loading == nil {
		t.Fatal("switching commits did not request its files")
	}
	m.sourceClick(otherID, now.Add(time.Millisecond))
	if h.git.selected != "" || h.loading != nil || loading.ctx.Err() == nil {
		t.Fatal("a rapid second click did not collapse the commit and cancel its file request")
	}
}

func TestGitHistoryPagingKeepsOriginalHead(t *testing.T) {
	r := sourceTestRepository(t)
	job := fileIOJob{ctx: t.Context(), backend: r.Backend, root: r.Root, relative: "file", gitHistory: &gitHistoryQuery{}}
	if result, err := executeGitHistory(&job); err != nil || len(result.commits) != 0 {
		t.Fatalf("unborn Git history: %+v, %v", result, err)
	}
	for i := range sourceHistoryPageSize + 1 {
		sourceTestWrite(t, r, "file", fmt.Sprint(i))
		sourceTestGit(t, r, "add", "file")
		sourceTestGit(t, r, "commit", "-m", fmt.Sprint(i))
	}
	page, err := executeGitHistory(&job)
	if err != nil || !page.more || len(page.commits) != sourceHistoryPageSize {
		t.Fatalf("first Git history page: %+v, %v", page, err)
	}
	sourceTestWrite(t, r, "file", "new")
	sourceTestGit(t, r, "commit", "-am", "new tip")
	q := page.query
	q.offset = len(page.commits)
	job.gitHistory = &q
	page, err = executeGitHistory(&job)
	if err != nil || page.more || len(page.commits) != 1 || page.commits[0].subject != "0" {
		t.Fatalf("last Git history page: %+v, %v", page, err)
	}
}
