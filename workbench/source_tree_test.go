package workbench

import (
	"fmt"
	"net/url"
	"slices"
	"testing"
)

func sourceChangesFixture(count int) sourceSnapshot {
	s := sourceSnapshot{Files: make([]sourceFile, count)}
	for i := range s.Files {
		s.Files[i] = sourceFile{Path: fmt.Sprintf("folder%04d/file%05d.go", i/20, i), Index: 'M', Work: 'M'}
	}
	s.Groups[1], s.Groups[2] = s.Files, s.Files
	return s
}

func TestSourceChangesWindowCache(t *testing.T) {
	m := &workspaceModel{}
	s := m.sourceState()
	s.Snapshot = sourceChangesFixture(4000)
	s.changesHeight = 200
	s.changeRanges()
	rows := s.changeTrees[1].rows
	s.changesPosition = 32 + 2000*sourceChangeRowHeight
	windows := s.changeRanges()
	if windows[1].First > 2000 || windows[1].End <= 2000 || windows[1].End-windows[1].First > 33 || windows[2].End != 0 || &rows[0] != &s.changeTrees[1].rows[0] {
		t.Fatalf("scroll did not reuse a bounded row window: %+v", windows)
	}
	if n := testing.AllocsPerRun(100, func() { s.changeRanges() }); n != 0 {
		t.Fatalf("warm row window allocated %g times", n)
	}
	s.changesPosition++
	if s.changeRanges() != windows {
		t.Fatal("scrolling within a mounted band rebuilt the row window")
	}
	m.sourceAction("sc-folder:staged:folder0000")
	s.changeRanges()
	if len(s.changeTrees[1].rows) != len(rows)-20 || len(s.changeTrees[2].rows) != len(rows) {
		t.Fatal("folder folding changed the wrong group or retained descendants")
	}
	m.sourceAction("sc-group:staged")
	s.changeRanges()
	if len(s.changeTrees[1].rows) != 0 || len(s.changeTrees[2].rows) != len(rows) {
		t.Fatal("collapsed group retained rows or hid another group")
	}
	s.Snapshot = sourceChangesFixture(1)
	windows = s.changeRanges()
	if windows[2] != (sourceRowRange{End: 2}) || s.changeTrees[2].rows[1].File != &s.Snapshot.Files[0] {
		t.Fatalf("shrinking the snapshot retained stale rows or an empty window: %+v", windows)
	}
	for _, row := range rows {
		if row.File != nil {
			t.Fatal("collapsed cache retained file references")
		}
	}
}

func TestSourceChangesFirstStageScroll(t *testing.T) {
	const bottom = sourceChangeGroupHeight + 42*sourceChangeRowHeight - 200
	for _, test := range []struct {
		name          string
		start, offset float32
		folded        bool
	}{
		{"new group and folder", 120, sourceChangeGroupHeight + 2*sourceChangeRowHeight, false},
		{"folded group", 120, sourceChangeGroupHeight, true},
		{"clamped at bottom", bottom, sourceChangeGroupHeight + sourceChangeRowHeight, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := &pencodeSourceControl{Snapshot: sourceChangesFixture(40), changesHeight: 200, changesPosition: test.start}
			s.Collapsed = map[string]bool{"group:staged": test.folded}
			groups := &s.Snapshot.Groups
			groups[1] = nil
			s.changeRanges()
			groups[1], groups[2] = groups[2][:1], groups[2][1:]
			s.restoreChanges = true
			for range 2 {
				s.changeRanges()
				if got, want := s.changesPosition, test.start+test.offset; got != want {
					t.Fatalf("scroll position = %g, want %g", got, want)
				}
			}
		})
	}
}

func TestSourceControlHistoryTree(t *testing.T) {
	m := &workspaceModel{}
	s := m.sourceState()
	s.SelectedHash, s.ExpandedCommit = "commit", 31
	s.CommitFiles = []sourceFile{
		{Path: "docs/manual/main.md", Index: 'A'},
		{Path: "docs/readme.md", Index: 'M'},
		{Path: "font/system.go", Index: 'M'},
		{Path: "internal/example/main.go", Index: 'M'},
		{Path: "root.go", Index: 'D'},
	}
	wantPaths := []string{"docs", "docs/manual", "docs/manual/main.md", "docs/readme.md", "font", "font/system.go", "internal", "internal/example", "internal/example/main.go", "root.go"}
	wantDepths := []int{0, 1, 2, 1, 0, 1, 0, 1, 2, 0}
	rows := s.historyTree()
	if len(rows) != len(wantPaths) {
		t.Fatalf("history tree has %d rows, want %d", len(rows), len(wantPaths))
	}
	for i, row := range rows {
		if row.Path != wantPaths[i] || row.Depth != wantDepths[i] {
			t.Fatalf("row %d: path=%q depth=%d", i, row.Path, row.Depth)
		}
	}
	if s.graphDetailsHeight() != 270 {
		t.Fatal("graph height must include every directory and file without an eight-row cap")
	}
	var view sourceVNodeView
	view.reset()
	m.sourceFileTree(&view, sourceTreeScope{collapsed: s.Collapsed}, "history", "Commit files", rows, sourceRowRange{End: len(rows)}, 30)
	if !slices.Contains(view.clicks, "sc-folder:history:docs/manual") || !slices.Contains(view.clicks, "sc-open:history:"+url.PathEscape("docs/manual/main.md")) {
		t.Fatal("history tree is missing folder toggles or file actions")
	}
	for _, group := range view.groups[:view.used] {
		if group.node.Tag == "h3" {
			t.Fatal("history files must not render a heading")
		}
		if group.node.Tag == "span" && group.node.Key == sourceVNodeKey("span", "name") && group.node.Text == "docs/manual/main.md" {
			t.Fatal("history tree file labels must use their basename")
		}
	}
	s.GraphScrollY = -float32(s.graphOffset(70))
	m.sourceAction("sc-folder:history:docs")
	if len(s.historyTree()) != 7 || s.graphDetailsHeight() != 189 || s.GraphScrollY != -float32(s.graphOffset(70)) || !s.RestoreGraph {
		t.Fatal("collapsing a directory did not resize the graph while preserving the visible commit")
	}
	m.sourceAction("sc-folder:history:docs")
	if len(s.historyTree()) != 10 || s.GraphScrollY != -float32(s.graphOffset(70)) {
		t.Fatal("expanding a directory did not restore all rows and preserve the visible commit")
	}
	if allocations := testing.AllocsPerRun(100, func() {
		_ = s.historyTree()
		_ = s.graphOffset(70)
		_ = s.graphCommitAt(2200)
	}); allocations != 0 {
		t.Fatalf("unchanged tree and graph sizing allocated %g times", allocations)
	}
}

func TestSourceControlHistoryTreeNestedCollapse(t *testing.T) {
	m := &workspaceModel{}
	s := m.sourceState()
	s.SelectedHash = "commit"
	s.CommitFiles = []sourceFile{
		{Path: "resources-extra/keep.go"},
		{Path: "resources/nested/a.go"},
		{Path: "resources/nested/b.go"},
		{Path: "resources/root.go"},
	}
	m.sourceAction("sc-folder:history:resources/nested")
	m.sourceAction("sc-folder:history:resources")
	rows := s.historyTree()
	if len(rows) != 3 || rows[0].Path != "resources-extra" || rows[1].Path != "resources-extra/keep.go" || rows[2].Path != "resources" {
		t.Fatal("collapsed directories hid a sibling with the same prefix or retained descendants")
	}
	m.sourceAction("sc-folder:history:resources")
	rows = s.historyTree()
	if len(rows) != 5 || rows[3].Path != "resources/nested" || rows[4].Path != "resources/root.go" {
		t.Fatal("reopening a parent lost the nested directory's collapsed state")
	}
	s.CommitFiles = []sourceFile{{Path: "new.go"}}
	if rows = s.historyTree(); len(rows) != 1 || rows[0].Path != "new.go" {
		t.Fatal("a newly loaded commit reused stale tree rows")
	}
}
