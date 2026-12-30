package workbench

import (
	"fmt"
	"testing"

	"github.com/onix-engine/onix"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
)

func sourceGraphApp(t testing.TB) (*onix.App, *workspaceModel, *input.State) {
	t.Helper()
	app, m := sourceChangesApp(t, 0)
	s := m.sourceState()
	edges := []sourceEdge{{}, {From: 1, To: 1, Color: 1}, {From: 2, To: 2, Color: 2}}
	s.Snapshot.Commits = make([]sourceCommit, 256)
	for i := range s.Snapshot.Commits {
		s.Snapshot.Commits[i] = sourceCommit{
			Hash: fmt.Sprintf("%08x", i), Subject: fmt.Sprintf("commit-%d", i),
			Date: "2026-12-01", Author: "Test", Incoming: true, Edges: edges,
		}
	}
	m.sourceChanged()
	for range 3 {
		if _, err := app.Step(); err != nil {
			t.Fatal(err)
		}
	}
	state, _ := app.World.GetResource[*input.State]()
	return app, m, state
}

func TestSourceGraphScrollFrame(t *testing.T) {
	app, m, state := sourceGraphApp(t)
	s := m.sourceState()
	graph, _ := m.fontResources.HTMLNode(m.surface, "sc-graph")
	area, _ := graph.ScrollContainer()
	bounds, _ := graph.Bounds()
	scale := float32(1)
	check := func() {
		t.Helper()
		scroll := m.fontResources.Ref[scene.UIScroll](area)
		y := scroll.Position.Y()
		if s.GraphScrollY != y {
			t.Fatalf("native scroll=%g, graph=%g", y, s.GraphScrollY)
		}

		first := s.graphCommitAt(int(-y))
		last := s.graphCommitAt(int(-y + scroll.ViewportSize.Y() - 1))
		painted := make(map[string]float32)
		for _, access := range app.World.Query2[scene.Text2D, scene.UIGlobalTransform]().All {
			global := access.B.Ref()
			clip, ok := global.ClipRect()
			if ok && clip.Width > 0 && clip.Height > 0 && global.Matrix[13] >= clip.Y && global.Matrix[13] < clip.Y+clip.Height {
				painted[access.A.Ref().Value.String()] = global.Matrix[13] / scale
			}
		}
		for i := first; i <= last; i++ {
			row := editorContextBounds(t, m, "sc-commit:"+s.Snapshot.Commits[i].Hash)
			top := row.Y + y
			if top >= bounds.Y && top+row.Height <= bounds.Y+scroll.ViewportSize.Y() {
				if textY, ok := painted[s.Snapshot.Commits[i].Subject]; !ok || textY < top || textY >= top+row.Height {
					t.Fatalf("missing commit %d at %g, text y=%g, scroll y=%g window %d+%d", i, top, textY, y, s.GraphFirst, s.GraphVisible)
				}
			}
			if diff := row.Y - bounds.Y - float32(s.graphOffset(i)); diff > 0.1 || diff < -0.1 {
				t.Fatalf("commit %d at %g, graph at %g", i, row.Y, bounds.Y)
			}
		}
	}
	wheel := func(dy float64) {
		t.Helper()
		before := s.GraphScrollY
		state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64((bounds.X + 50) * scale), Y: float64((bounds.Y + 60) * scale)})
		state.Enqueue(input.Event{Kind: input.EventMouseWheel, WheelY: dy})
		languageInteractionStep(t, app)
		check()
		if before == s.GraphScrollY {
			t.Fatalf("wheel %g did not scroll", dy)
		}
	}
	for _, dy := range []float64{-32, -8, 26, -24, 38, -1, -2, -2.25, -1, -1, 2, -100, 4, 1, 1, -4, 45} {
		wheel(dy)
	}
	// A workbench refresh can coincide with wheel input at a scaled viewport.
	m.setZoom(m.fontResources, 150)
	scale = 1.5
	for range 3 {
		languageInteractionStep(t, app)
	}
	bounds, _ = graph.Bounds()
	m.sourceChanged()
	wheel(-32)
	position := s.GraphScrollY
	editorContextClick(t, app, m, state, "sc-view-changes")
	if _, ok := m.fontResources.HTMLNode(m.surface, "sc-graph"); ok {
		t.Fatal("changes view still mounts the commit graph")
	}
	editorContextClick(t, app, m, state, "sc-view-overview")
	graph, _ = m.fontResources.HTMLNode(m.surface, "sc-graph")
	area, _ = graph.ScrollContainer()
	bounds, _ = graph.Bounds()
	if s.GraphScrollY != position {
		t.Fatalf("switching views moved the graph from %g to %g", position, s.GraphScrollY)
	}
	check()
	// A changed history resets the viewport before the first new row paints.
	next := s.Snapshot
	next.HistoryRefs = "new tip"
	next.Commits = next.Commits[:sourceHistoryPageSize]
	s.applySourceSnapshot(&next, false)
	m.sourceChanged()
	languageInteractionStep(t, app)
	check()
	if n := testing.AllocsPerRun(100, func() { m.syncSourcePanelScroll(m.fontResources) }); n != 0 {
		t.Fatalf("stable source panel scroll allocated %g times", n)
	}
}

func BenchmarkSourceGraphScroll(b *testing.B) {
	for _, dy := range []float64{1, 8, 32} {
		b.Run(fmt.Sprint(dy), func(b *testing.B) {
			app, m, state := sourceGraphApp(b)
			graph, _ := m.fontResources.HTMLNode(m.surface, "sc-graph")
			area, _ := graph.ScrollContainer()
			bounds, _ := graph.Bounds()
			state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(bounds.X + 100), Y: float64(bounds.Y + 100)})
			delta := -dy
			b.ReportAllocs()
			for b.Loop() {
				scroll := m.fontResources.Ref[scene.UIScroll](area)
				if scroll.Position.Y() <= scroll.ViewportSize.Y()-scroll.ContentSize.Y() {
					delta = dy
				} else if scroll.Position.Y() == 0 {
					delta = -dy
				}
				state.Enqueue(input.Event{Kind: input.EventMouseWheel, WheelY: delta})
				if _, err := app.Step(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
