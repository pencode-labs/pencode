package workbench

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/scene"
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
	commit := h.git.commits[0]
	if commit.author != "Test" || commit.shortHash != h.git.query.head[:8] || !strings.Contains(commit.tooltip, h.git.query.head) {
		t.Fatalf("missing Git metadata: %+v", commit)
	}
	checkMode := func(git bool) {
		t.Helper()
		for id, active := range map[string]bool{"sc-local-mode": !git, "sc-local-git-mode": git} {
			node, _ := m.fontResources.HTMLNode(m.surface, id)
			if pressed, _ := node.Attribute("aria-pressed"); pressed != boolAttribute(active) {
				t.Fatalf("%s pressed=%q, want %t", id, pressed, active)
			}
		}
	}
	checkMode(true)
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
	checkMode(false)
	if h.scope != name || h.git != nil {
		t.Fatalf("local history after switching modes: %+v", h)
	}
	editorContextClick(t, app, m, state, "sc-local-git-mode")
	waitHistory()
	checkMode(true)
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

func TestGitHistoryCompactColumns(t *testing.T) {
	app, m := sourceChangesApp(t, 0)
	// Exercise the compact history layout (at most 455px) at 150% zoom.
	m.sidebarWidthStyle = "width:320px;"
	commit := gitHistoryCommit{id: gitHistoryOpenPrefix + "abcd1234", subject: "Update", author: "Alice", shortHash: "abcd1234", date: "12-28 15:25"}
	scope := strings.Repeat("long-directory/", 12) + "table.xlsx"
	h := &m.sourceState().history
	h.scope, h.expanded, h.git = scope, true, &gitFileHistory{commits: []gitHistoryCommit{commit}}
	h.revision++
	m.sourceChanged()
	for _, zoom := range []int{100, 150, 70} {
		m.setZoom(m.fontResources, zoom)
		for range 2 {
			languageInteractionStep(t, app)
		}
		title := editorContextBounds(t, m, "sc-local-title")
		git := editorContextBounds(t, m, "sc-local-git-mode")
		local := editorContextBounds(t, m, "sc-local-mode")
		row := editorContextBounds(t, m, commit.id)
		if title.X+title.Width > git.X || git.X+git.Width > local.X || local.Y >= title.Y+title.Height || row.Height != 36 {
			t.Fatalf("history layout at %d%%: title=%+v git=%+v local=%+v row=%+v", zoom, title, git, local, row)
		}
		scale := float32(zoom) / 100
		positions := make(map[string]float32)
		for _, item := range app.World.Query2[scene.Text2D, scene.UIGlobalTransform]().All {
			pos := item.B.Ref().Matrix
			if y := pos[13] / scale; y >= row.Y && y < row.Y+row.Height {
				positions[item.A.Ref().Value.String()] = pos[12] / scale
			}
		}
		subject, author, hash, clock := positions["Update"], positions["Alice"], positions["abcd1234"], positions["15:25"]
		if subject < row.X || clock <= subject || clock >= row.X+row.Width {
			t.Fatalf("missing subject or time at %d%%: %v", zoom, positions)
		}
		if zoom == 150 {
			if hash != 0 || author != 0 {
				t.Fatalf("narrow history retained secondary columns: %v", positions)
			}
		} else if !(subject < author && author < hash && hash < clock) {
			t.Fatalf("misaligned columns at %d%%: %v", zoom, positions)
		}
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
