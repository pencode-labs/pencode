package workbench

import (
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
)

func TestSourceChangesResize(t *testing.T) {
	for _, zoom := range []int{100, 150, 70} {
		t.Run(strconv.Itoa(zoom), func(t *testing.T) {
			app, m := sourceChangesApp(t, 1)
			world := m.fontResources
			state, _ := app.World.GetResource[*input.State]()
			m.setZoom(world, zoom)
			for range 2 {
				languageInteractionStep(t, app)
			}
			scale := float64(zoom) / 100
			drag := func(ref string, target pencodeResizeTarget, dx float64, coalesced bool) {
				t.Helper()
				b := editorContextBounds(t, m, ref)
				x, y := float64(b.X+b.Width/2)*scale, float64(b.Y+b.Height/2)*scale
				state.Enqueue(input.Event{Kind: input.EventMouseMove, X: x, Y: y})
				languageInteractionStep(t, app)
				if got := state.Cursor(); got != input.CursorEWResize {
					t.Fatalf("hovering %s showed %s", ref, got)
				}
				state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
				if !coalesced {
					languageInteractionStep(t, app)
					if m.resize.target != target {
						t.Fatal("separator did not start resizing")
					}
				}
				state.Enqueue(input.Event{Kind: input.EventMouseMove, X: x + dx*scale, Y: y})
				if !coalesced {
					languageInteractionStep(t, app)
				}
				state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x + dx*scale, Y: y})
				for range 2 {
					languageInteractionStep(t, app)
				}
				if m.resize.target != pencodeResizeNone {
					t.Fatal("release left a resize active")
				}
			}
			before := editorContextBounds(t, m, "sc-changes")
			body := editorContextBounds(t, m, "sc-main")
			history := editorContextBounds(t, m, "sc-history")
			handle := editorContextBounds(t, m, "sc-changes-resize")
			checkGraphActions := func() {
				t.Helper()
				history := editorContextBounds(t, m, "sc-history")
				list := editorContextBounds(t, m, "sc-graph")
				left := history.X
				for _, id := range []string{"sc-refresh", "sc-op:fetch", "sc-op:pull", "sc-op:push", "sc-op:abort", "sc-panel-close"} {
					button := editorContextBounds(t, m, id)
					if button.X < left || button.Y < history.Y || button.Y+button.Height > list.Y {
						t.Fatalf("%s is outside the graph header or overlaps another action: button=%+v history=%+v list=%+v", id, button, history, list)
					}
					left = button.X + button.Width
				}
				if inset := history.X + history.Width - left; inset < -1 || inset > 8 {
					t.Fatalf("graph actions are not aligned to the right: inset=%v", inset)
				}
			}
			checkGraphActions()
			panel := editorContextBounds(t, m, "bottom-panel")
			if history.Y-panel.Y > 2 {
				t.Fatalf("the source panel has an extra title row: panel=%+v history=%+v", panel, history)
			}
			if math.Abs(float64(before.Width-min(max(body.Width*.65, 190), body.Width-206))) > 1 {
				t.Fatalf("unexpected default changes width: changes=%+v body=%+v", before, body)
			}
			if handle.Width != 6 || handle.X < before.X+before.Width-1 || handle.X+handle.Width > history.X+1 || handle.Height != body.Height {
				t.Fatalf("separator is outside the boundary: changes=%+v handle=%+v history=%+v", before, handle, history)
			}
			drag("sc-changes-resize", pencodeResizeSourceChanges, -40, false)
			after := editorContextBounds(t, m, "sc-changes")
			nextHistory := editorContextBounds(t, m, "sc-history")
			if math.Abs(float64(after.Width-before.Width)+40) > 1 || math.Abs(float64(history.Width-nextHistory.Width)+40) > 1 {
				t.Fatalf("drag did not resize both panes: changes %v -> %v, history %v -> %v", before, after, history, nextHistory)
			}
			drag("sc-changes-resize", pencodeResizeSourceChanges, 20, true)
			if next := editorContextBounds(t, m, "sc-changes"); math.Abs(float64(next.Width-after.Width)-20) > 1 {
				t.Fatalf("coalesced drag lost the press origin: %v -> %v", after, next)
			}
			drag("sc-changes-resize", pencodeResizeSourceChanges, 10000, false)
			after = editorContextBounds(t, m, "sc-changes")
			nextHistory = editorContextBounds(t, m, "sc-history")
			if math.Abs(float64(after.Width-(body.Width-206))) > 1 || nextHistory.Width < 200 {
				t.Fatalf("drag did not preserve graph minimum width: changes=%+v history=%+v body=%+v", after, nextHistory, body)
			}
			checkGraphActions()
			if zoom != 150 {
				m.setZoom(world, 150)
				for range 2 {
					languageInteractionStep(t, app)
				}
				narrowBody := editorContextBounds(t, m, "sc-main")
				narrowChanges := editorContextBounds(t, m, "sc-changes")
				if narrowChanges.Width > narrowBody.Width-206+1 || editorContextBounds(t, m, "sc-history").Width < 200 {
					t.Fatalf("chosen width squeezed the graph after zooming: changes=%+v body=%+v", narrowChanges, narrowBody)
				}
				m.setZoom(world, zoom)
				for range 2 {
					languageInteractionStep(t, app)
				}
			}
			drag("sc-changes-resize", pencodeResizeSourceChanges, -10000, false)
			if next := editorContextBounds(t, m, "sc-changes"); next.Width != 190 {
				t.Fatalf("changes minimum width: %+v", next)
			}
			pane := editorContextBounds(t, m, "sc-changes")
			checkGroupAction := func(group, id string) {
				t.Helper()
				toggle := editorContextBounds(t, m, "sc-group:"+group)
				button := editorContextBounds(t, m, id)
				if button.Width != 22 || button.Height != 22 || button.X < toggle.X+toggle.Width-1 || button.X+button.Width > pane.X+pane.Width-8 ||
					math.Abs(float64(button.Y+button.Height/2-toggle.Y-toggle.Height/2)) > 1 {
					t.Fatalf("bulk action %s is outside its group row: button=%+v toggle=%+v pane=%+v", id, button, toggle, pane)
				}
			}
			checkGroupAction("changes", "sc-discard-all")
			checkGroupAction("changes", "sc-stage-all")
			checkGroupAction("staged", "sc-unstage-all")
			button := editorContextBounds(t, m, "sc-discard-all")
			x, y := float64(button.X+button.Width/2)*scale, float64(button.Y+button.Height/2)*scale
			toggle := editorContextBounds(t, m, "sc-group:changes")
			state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(toggle.X+toggle.Width/2) * scale, Y: y})
			languageInteractionStep(t, app)
			state.Enqueue(input.Event{Kind: input.EventMouseMove, X: x, Y: y})
			languageInteractionStep(t, app)
			state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
			state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x, Y: y})
			languageInteractionStep(t, app)
			if s := m.sourceState(); s.Prompt != "discard-all" || s.Collapsed["group:changes"] {
				t.Fatal("bulk discard click toggled the group or failed to open confirmation")
			}
			m.sourceAction("sc-prompt-cancel")
			snapshot := &m.sourceState().Snapshot
			snapshot.Files = append(snapshot.Files, sourceFile{Path: "conflict.txt", Conflict: true})
			snapshot.Groups[0] = snapshot.Files[1:]
			m.sourceChanged()
			languageInteractionStep(t, app)
			checkGroupAction("merge", "sc-stage-merge-all")
			// The cached panel and a rebuilt panel must retain the chosen width.
			message, _ := world.HTMLNode(m.surface, "sc-message")
			for _, panel := range []pencodePanel{pencodePanelOutput, pencodePanelSourceControl} {
				m.bottom.active = panel
				m.sourceState().CommitMessage = "resize retained"
				m.sourceChanged()
				for range 2 {
					languageInteractionStep(t, app)
				}
			}
			if next := editorContextBounds(t, m, "sc-changes"); next.Width != 190 {
				t.Fatalf("reopening reset the chosen width: %+v", next)
			}
			if current, _ := world.HTMLNode(m.surface, "sc-message"); current != message {
				t.Fatal("resizing replaced the commit input")
			}
			repositories := editorContextBounds(t, m, "sc-repositories")
			drag("sc-repositories-resize", pencodeResizeSourceRepositories, 35, true)
			resized := editorContextBounds(t, m, "sc-repositories")
			if resized.Width < 120 || resized.Width > 420.5 {
				t.Fatalf("repository divider did not resize the sidebar: before=%+v after=%+v", repositories, resized)
			}
			togglePane := func(slide *sidebarSlide, prefix, pane, next string) {
				t.Helper()
				before := editorContextBounds(t, m, next)
				editorContextClick(t, app, m, state, prefix+"-toggle")
				slide.slideStart = time.Now().Add(-sidebarSlideDuration / 2)
				languageInteractionStep(t, app)
				during := editorContextBounds(t, m, next)
				moving := editorContextBounds(t, m, pane)
				if _, ok := world.HTMLNode(m.surface, prefix+"-resize"); ok {
					t.Fatalf("%s kept its divider while sliding", pane)
				}
				slide.slideStart = time.Now().Add(-sidebarSlideDuration)
				languageInteractionStep(t, app)
				after := editorContextBounds(t, m, next)
				if during.X <= min(before.X, after.X) || during.X >= max(before.X, after.X) ||
					moving.X+moving.Width > during.X || during.X > moving.X+moving.Width+6 ||
					math.Abs(float64(moving.Width+6-36)-math.Abs(float64(before.X-after.X))) > 1 {
					t.Fatalf("%s did not slide intact: pane=%+v next=%+v -> %+v -> %+v", pane, moving, before, during, after)
				}
			}
			togglePane(&m.resize.repositories, "sc-repositories", "sc-repositories", "sc-main")
			collapsed := editorContextBounds(t, m, "sc-repositories")
			if collapsed.Width != 36 || !m.sourceState().RepositoriesCollapsed {
				t.Fatalf("repository sidebar did not collapse: %+v", collapsed)
			}
			for _, ref := range []string{"sc-repositories-list", "sc-repositories-resize"} {
				node, _ := world.HTMLNode(m.surface, ref)
				if _, visible := node.Bounds(); visible {
					t.Fatalf("%s remains visible after collapsing the repository sidebar", ref)
				}
			}
			togglePane(&m.resize.repositories, "sc-repositories", "sc-repositories", "sc-main")
			if expanded := editorContextBounds(t, m, "sc-repositories"); expanded.Width != resized.Width {
				t.Fatalf("expanding failed to restore the selected width: resized=%+v expanded=%+v", resized, expanded)
			}
			if current, _ := world.HTMLNode(m.surface, "sc-message"); current != message {
				t.Fatal("collapsing the repository sidebar replaced the commit input")
			}
			togglePane(&m.resize.history, "sc-local", "sc-local-history", "sc-body")
			local := editorContextBounds(t, m, "sc-local-history")
			divider := editorContextBounds(t, m, "sc-local-resize")
			if divider.X != local.X+local.Width || divider.Height != local.Height || divider.Width != 6 {
				t.Fatalf("history divider is outside the pane boundary: history=%+v divider=%+v", local, divider)
			}
			drag("sc-local-resize", pencodeResizeFileHistory, -24, false)
			narrow := editorContextBounds(t, m, "sc-local-history")
			if math.Abs(float64(narrow.Width-max(120, local.Width-24))) > 1 {
				t.Fatalf("history drag changed width from %v to %v", local.Width, narrow.Width)
			}
			editorContextClick(t, app, m, state, "sc-local-git-mode")
			if git := editorContextBounds(t, m, "sc-local-history"); git.Width != narrow.Width {
				t.Fatalf("switching to Git history reset the width to %v", git.Width)
			}
			drag("sc-local-resize", pencodeResizeFileHistory, 40, true)
			wide := editorContextBounds(t, m, "sc-local-history")
			if math.Abs(float64(wide.Width-narrow.Width)-40) > 1 {
				t.Fatalf("Git history drag changed width from %v to %v", narrow.Width, wide.Width)
			}
			togglePane(&m.resize.history, "sc-local", "sc-local-history", "sc-body")
			if _, ok := world.HTMLNode(m.surface, "sc-local-resize"); ok {
				t.Fatal("collapsed history kept its divider")
			}
			togglePane(&m.resize.history, "sc-local", "sc-local-history", "sc-body")
			if next := editorContextBounds(t, m, "sc-local-history"); next.Width != wide.Width {
				t.Fatalf("reopening history reset the width to %v", next.Width)
			}
			state.PressMouse(input.MouseLeft, 0, 0)
			state.EndFrame()
			m.resize = pencodeWorkbenchResize{target: pencodeResizeSourceChanges, size: 190}
			if n := testing.AllocsPerRun(100, func() {
				if m.updateWorkbenchResize(world, state) != 0 {
					t.Fatal("stationary drag requested another render")
				}
			}); n != 0 {
				t.Fatalf("stationary source resize allocated %g times", n)
			}
			m.sourceState().Notice = "Modal open"
			if m.updateWorkbenchResize(world, state) != pencodeRefreshSourcePanel || m.resize.target != pencodeResizeNone {
				t.Fatal("source modal did not cancel resizing")
			}
		})
	}
}

func TestSourcePaneSlideReversal(t *testing.T) {
	app, m := sourceChangesApp(t, 1)
	state, _ := app.World.GetResource[*input.State]()
	world, s := m.fontResources, m.sourceState()
	before := editorContextBounds(t, m, "sc-main")
	editorContextClick(t, app, m, state, "sc-repositories-toggle")
	slide := &m.resize.repositories
	if n := testing.AllocsPerRun(50, func() {
		for elapsed := sidebarSlideStep; elapsed < sidebarSlideDuration; elapsed += sidebarSlideStep {
			m.updateSidebarSlide(world, slide.slideStart.Add(elapsed))
		}
	}); n != 0 {
		t.Errorf("warm source slide allocated %g times", n)
	}
	slide.slideStart = time.Now().Add(-sidebarSlideDuration / 2)
	languageInteractionStep(t, app)
	midway := editorContextBounds(t, m, "sc-main")
	editorContextClick(t, app, m, state, "sc-repositories-toggle")
	if reversing := editorContextBounds(t, m, "sc-main"); s.RepositoriesCollapsed || reversing.X < midway.X || reversing.X >= before.X {
		t.Fatalf("repository toggle did not reverse in place: %+v -> %+v", midway, reversing)
	}
	slide.slideStart = time.Now().Add(-sidebarSlideDuration)
	languageInteractionStep(t, app)
	if after := editorContextBounds(t, m, "sc-main"); after != before {
		t.Fatalf("reversing did not restore the responsive layout: %+v -> %+v", before, after)
	}
}

func TestSourcePanesSlideTogether(t *testing.T) {
	app, m := sourceChangesApp(t, 1)
	state, _ := app.World.GetResource[*input.State]()
	editorContextClick(t, app, m, state, "sc-local-toggle")
	editorContextClick(t, app, m, state, "sc-repositories-toggle")
	r := &m.resize
	start := time.Now().Add(-sidebarSlideDuration / 2)
	r.history.slideStart, r.repositories.slideStart = start, start
	languageInteractionStep(t, app)
	body := editorContextBounds(t, m, "sc-body")
	repos := editorContextBounds(t, m, "sc-repositories")
	main := editorContextBounds(t, m, "sc-main")
	if r.history.slideDistance == 0 || r.repositories.slideDistance == 0 ||
		math.Abs(float64(repos.Width-36-r.repositories.slideDistance)) > 1 ||
		main.X <= body.X+36 || main.X >= body.X+repos.Width {
		t.Fatalf("repository slide did not track the space left by history: body=%+v repositories=%+v main=%+v", body, repos, main)
	}
	m.bottom.active = pencodePanelOutput
	m.sourceChanged()
	languageInteractionStep(t, app)
	m.bottom.active = pencodePanelSourceControl
	m.sourceChanged()
	languageInteractionStep(t, app)
	if r.history.slideDistance != 0 || r.repositories.slideDistance != 0 || editorContextBounds(t, m, "sc-repositories").Width != 36 {
		t.Fatal("reopening Source Control retained a partial slide")
	}
	editorContextBounds(t, m, "sc-local-resize")
}
