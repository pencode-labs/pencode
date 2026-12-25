package workbench

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
)

func sourceCompareFixture(t *testing.T) (sourceRepository, string, string) {
	t.Helper()
	r := sourceTestRepository(t)
	commit := func(name, subject string) string {
		sourceTestWrite(t, r, name, subject+"\n")
		sourceTestGit(t, r, "add", "--all")
		sourceTestGit(t, r, "commit", "-m", subject)
		return sourceTestGit(t, r, "rev-parse", "HEAD")
	}
	commit("resources/main.go", "package demo")
	sourceTestGit(t, r, "switch", "-c", "feature/topic")
	topic := commit("incoming.txt", "incoming <test> 变更")
	sourceTestGit(t, r, "update-ref", "refs/remotes/origin/feature/topic", topic)
	sourceTestGit(t, r, "switch", "main")
	current := commit("current.txt", "current")
	return r, current, topic
}

func TestSourceControlBranchCompare(t *testing.T) {
	r, current, topic := sourceCompareFixture(t)
	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", "resources/main.go")
	app, m, _, state := languageInteractionFixture(t)
	s := m.sourceState()
	click := func(id string) { t.Helper(); editorContextClick(t, app, m, state, id) }
	rightClick := func(id string) {
		t.Helper()
		b := editorContextBounds(t, m, id)
		zoom := float64(m.settings.Zoom) / 100
		x, y := float64(b.X+10)*zoom, float64(b.Y+10)*zoom
		for _, kind := range []input.EventKind{input.EventMouseMove, input.EventMouseDown, input.EventMouseUp} {
			state.Enqueue(input.Event{Kind: kind, Button: input.MouseRight, X: x, Y: y})
		}
		languageInteractionStep(t, app)
	}
	click("status-source-control")
	sourceWait(t, app, m)
	open := func(ref string) {
		t.Helper()
		click("sc-branches")
		click("sc-branch:" + ref)
		click("sc-branch-compare")
		sourceWait(t, app, m)
	}
	open("refs/heads/feature/topic")
	tab := s.activeTab()
	if tab == nil || tab.branches == nil || tab.Preview || m.languageDiffTab() != nil || len(s.Tabs) != 1 {
		t.Fatal("expected a pinned branch comparison")
	}
	c := tab.branches
	if c.message != "" || len(c.panes[0].rows) != 1 || len(c.panes[1].rows) != 1 || c.panes[0].rows[0].hash != current || c.panes[1].rows[0].hash != topic || c.panes[1].rows[0].subject != "incoming <test> 变更" {
		t.Fatalf("unexpected comparison: %+v", c)
	}
	left, right := editorContextBounds(t, m, "sc-compare-left:0"), editorContextBounds(t, m, "sc-compare-right:0")
	if left.Height != sourceCompareRowHeight || right.Height != left.Height || right.X < left.X+left.Width || right.Y != left.Y || left.Width < 100 {
		t.Fatalf("expected split lists, left=%+v right=%+v", left, right)
	}
	open("refs/heads/feature/topic")
	if s.activeTab() != tab || len(s.Tabs) != 1 {
		t.Fatal("duplicate comparison")
	}
	open("refs/remotes/origin/feature/topic")
	tab = s.activeTab()
	if len(s.Tabs) != 2 || tab == nil || tab.branches == nil || len(tab.branches.panes[1].rows) != 1 || tab.branches.panes[1].rows[0].hash != topic {
		t.Fatal("remote comparison lost the selected ref")
	}
	click("status-source-control")
	click("sc-compare-right:0")
	if tab.branches.selected == nil || tab.branches.selected.hash != topic {
		t.Fatal("commit selection failed")
	}
	rightClick("sc-compare-right:0")
	click("sc-op:code-graph")
	graph := s.activeTab()
	if graph == nil || graph.graph == nil || graph.Revision != topic || graph.Root != r.Root || s.MenuOpen {
		t.Fatal("branch comparison graph did not target the incoming commit")
	}
	click("sc-close-tab:" + graph.Key)
	rightClick("sc-compare-left:0")
	if !s.MenuOpen || s.MenuHash != current {
		t.Fatalf("missing current commit menu: %+v", tab.branches)
	}
	click("sc-op:cherry-pick")
	if s.Prompt != "" || s.Done != nil {
		t.Fatal("current-side commit can be picked")
	}
	rightClick("sc-compare-right:0")
	if !s.MenuOpen || s.MenuHash != topic {
		t.Fatal("wrong commit menu")
	}
	click("sc-op:cherry-pick")
	if s.Prompt != "cherry-pick" || s.PromptHash != topic || s.promptBranches().Current != "main" {
		t.Fatalf("unexpected prompt %q %q", s.Prompt, s.PromptHash)
	}
	click("sc-prompt-cancel")
	if sourceTestGit(t, r, "rev-parse", "HEAD") != current {
		t.Fatal("cancel changed HEAD")
	}
	rightClick("sc-compare-right:0")
	click("sc-op:cherry-pick")
	click("sc-prompt-confirm")
	sourceWait(t, app, m)
	if sourceTestGit(t, r, "rev-parse", "HEAD^") != current || sourceTestGit(t, r, "rev-parse", "feature/topic") != topic || sourceTestGit(t, r, "show", "HEAD:incoming.txt") != "incoming <test> 变更" {
		t.Fatal("pick did not apply the selected commit on main")
	}
	if s.activeTab() != tab || len(tab.branches.panes[0].rows) != 1 || len(tab.branches.panes[1].rows) != 0 || tab.branches.message != "" {
		t.Fatalf("comparison not refreshed after pick: %+v", tab.branches)
	}
	click("sc-close-tab:" + tab.Key)
	sourceWait(t, app, m)
	if len(s.Tabs) != 1 || s.activeTab() == nil || len(s.activeTab().branches.panes[1].rows) != 0 {
		t.Fatal("closing the remote comparison did not restore and refresh the local one")
	}
}

func TestSourceControlBranchCompareStaleDestination(t *testing.T) {
	r, main, topic := sourceCompareFixture(t)
	m := &workspaceModel{projectPath: r.Root, backend: r.Backend}
	s := m.sourceState()
	defer s.stop()
	s.Snapshot = sourceTestSnapshot(t, r)
	s.Prompt, s.PromptHash = "cherry-pick", topic
	s.promptPicker = &sourceBranchPicker{Root: r.Root, Current: "main"}
	sourceTestGit(t, r, "switch", "-c", "other")
	m.confirmSourceOperation()
	result := <-s.Done
	if result.Err == nil || !strings.Contains(result.Err.Error(), "branch changed") || sourceTestGit(t, r, "rev-parse", "HEAD") != main {
		t.Fatalf("stale destination: %v", result.Err)
	}
}

func TestSourceControlBranchCompareScroll(t *testing.T) {
	app, m := sourceChangesApp(t, 0)
	s := m.sourceState()
	c := &sourceBranchComparison{key: "compare:main:refs/heads/topic", refs: s.Snapshot.HistoryRefs}
	for side := range c.panes {
		p := &c.panes[side]
		p.rows = make([]sourceCompareCommit, 1000)
		for i := range p.rows {
			p.rows[i] = sourceCompareCommit{hash: fmt.Sprintf("%d%039d", side, i), subject: "Change", meta: "abcd1234 · Test · 2026-01-01", incoming: side == 1}
		}
		p.height = "height:48000px"
		p.setWindow(800)
	}
	s.Tabs = []*sourceTab{{Key: c.key, Kind: "compare", Path: "main ↔ topic", branches: c}}
	m.sourceAction("sc-tab:" + c.key)
	for range 3 {
		languageInteractionStep(t, app)
	}
	node, _ := m.fontResources.HTMLNode(m.surface, "sc-compare-right")
	area, _ := node.ScrollContainer()
	scroll := m.fontResources.Mut[scene.UIScroll](area)
	if scroll == nil || scroll.ContentSize.Y() != 48000 {
		t.Fatalf("missing comparison scroll area: %+v", scroll)
	}
	scroll.Position[1] = -810 * sourceCompareRowHeight
	for range 3 {
		languageInteractionStep(t, app)
	}
	if c.panes[0].scrollY != 0 || c.panes[1].window.First < 800 || len(s.view.clicks) > 90 {
		t.Fatalf("comparison window: left=%g right=%v buttons=%d", c.panes[0].scrollY, c.panes[1].window, len(s.view.clicks))
	}
	bounds := editorContextBounds(t, m, "sc-compare-right")
	if !m.compareContextMenu(m.fontResources, c, bounds.X+20, bounds.Y+20) || c.selected != &c.panes[1].rows[810] {
		t.Fatal("context menu did not account for scroll offset")
	}
	var view sourceVNodeView
	if n := testing.AllocsPerRun(100, func() { view.reset(); c.render(&view); view.nodes(); m.syncSourceScroll(m.fontResources) }); n != 0 {
		t.Fatalf("warm comparison allocated %g", n)
	}
}

func TestSourceControlBranchCompareOtherRepository(t *testing.T) {
	parent, main, topic := sourceCompareFixture(t)
	child := sourceRepository{Root: filepath.ToSlash(filepath.Join(parent.Root, "child")), Backend: parent.Backend}
	sourceTestGit(t, parent, "clone", parent.Root, child.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", parent.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", "resources/main.go")
	app, m, _, state := languageInteractionFixture(t)
	s := m.sourceState()
	editorContextClick(t, app, m, state, "status-source-control")
	sourceWait(t, app, m)
	if s.Snapshot.Repository.Root != parent.Root {
		t.Fatal("expected the parent repository")
	}
	editorContextClick(t, app, m, state, sourceRepositoryBranchPrefix+child.Root)
	sourceWait(t, app, m)
	b := editorContextBounds(t, m, "sc-branch:refs/remotes/origin/feature/topic")
	zoom := float64(m.settings.Zoom) / 100
	state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(b.X+15) * zoom, Y: float64(b.Y+10) * zoom})
	languageInteractionStep(t, app)
	editorContextClick(t, app, m, state, "sc-branch-compare")
	sourceWait(t, app, m)
	tab := s.activeTab()
	if tab == nil || tab.Root != child.Root || s.Snapshot.Repository.Root != child.Root || tab.branches == nil || tab.branches.message != "" {
		t.Fatalf("comparison did not follow repository selection: root=%q active=%q", s.Snapshot.Repository.Root, s.Active)
	}
	if tab.branches.panes[0].tip != main || tab.branches.panes[1].tip != topic {
		t.Fatal("compared wrong repository tips")
	}
}
