package workbench

import (
	"strconv"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func (m *workspaceModel) diffScroll(world *module.Content, side int) *scene.UIScroll {
	if node, ok := world.HTMLNode(m.surface, diffViewports[side]); ok {
		if area, ok := node.ScrollContainer(); ok {
			return world.Mut[scene.UIScroll](area)
		}
	}
	return nil
}

func (tab *sourceTab) initializeDiffView(view sourceDiffView) {
	tab.applyDiffView(view)
	if view.FirstChange >= 0 {
		// Leave three context rows above the first edit.
		tab.ScrollY = -float32(max(0, view.FirstChange-3) * 20)
		tab.FirstRow = sourceFirstVisibleRow(tab.ScrollY)
	}
}

func (tab *sourceTab) applyDiffView(view sourceDiffView) {
	tab.Rows, tab.CodeColumns, tab.Blocks = view.Rows, view.CodeColumns, view.Blocks
	tab.DiffRevision++
	tab.LineLayouts = view.Layouts
	tab.diffChanges = view.changes
	for side := range tab.LineLayouts {
		tab.LineLayouts[side].Revision = tab.DiffRevision
	}
	tab.DiffContent = tab.sourceText(1)
}

func sourceNextColumn(column int, ch rune) int {
	switch {
	case ch == '\t':
		return column + 4 - column%4
	case ch >= 0x1100:
		return column + 2
	default:
		return column + 1
	}
}

func sourceCodeColumns(text string) int {
	columns := 0
	for _, ch := range text {
		columns = sourceNextColumn(columns, ch)
	}
	return columns
}

func sourceFirstVisibleRow(y float32) int {
	return max(0, int(-y)/20-10) / 20 * 20
}

// Track each pane's applied position separately: a shorter viewport can clamp
// its offset without being mistaken for new wheel/scrollbar input next frame.
func (tab *sourceTab) syncScroll(scrolls [2]*scene.UIScroll, restore bool) bool {
	var movedX, movedY bool
	tab.ScrollX, movedX = tab.syncScrollAxis(scrolls, 0, tab.ScrollX, restore)
	tab.ScrollY, movedY = tab.syncScrollAxis(scrolls, 1, tab.ScrollY, restore)
	return movedX || movedY
}

func (tab *sourceTab) syncScrollAxis(scrolls [2]*scene.UIScroll, axis int, position float32, restore bool) (float32, bool) {
	leader := -1
	if !restore {
		for i, scroll := range scrolls {
			if scroll != nil && scroll.Position[axis] != tab.scrollApplied[i][axis] {
				position, leader = scroll.Position[axis], i
				break
			}
		}
	}
	if axis == 1 {
		for _, scroll := range scrolls {
			if scroll != nil {
				position = min(0, max(position, -max(scroll.ContentSize[axis]-scroll.ViewportSize[axis], 0)))
			}
		}
	}
	changed := false
	for i, scroll := range scrolls {
		if scroll == nil {
			continue
		}
		next := min(0, max(position, -max(scroll.ContentSize[axis]-scroll.ViewportSize[axis], 0)))
		changed = changed || next != scroll.Position[axis]
		scroll.Position[axis], tab.scrollApplied[i][axis] = next, next
		if i != leader {
			scroll.Momentum[axis] = 0
		}
	}
	return position, changed
}

func (tab *sourceTab) diffStorage() sourceDiffView {
	return sourceDiffView{Rows: tab.Rows, Blocks: tab.Blocks, Layouts: tab.LineLayouts, changes: tab.diffChanges}
}

// Use the selected conflict as a shared landmark. The result has extra marker
// lines, so interpolate to the ends of each pane's own scroll range.
func mapMergeScroll(position, fromMax, toMax, fromAnchor, toAnchor float32) float32 {
	fromAnchor = min(max(fromAnchor, 0), fromMax)
	toAnchor = min(max(toAnchor, 0), toMax)
	position = min(max(position, 0), fromMax)
	if position == fromAnchor {
		return toAnchor
	}
	if position < fromAnchor {
		return position * toAnchor / fromAnchor
	}
	return toAnchor + (position-fromAnchor)*(toMax-toAnchor)/(fromMax-fromAnchor)
}

// Give edge conflicts enough visual space to center their marker without
// adding whitespace to the editable document or to the saved merge result.
func (s *sourceMergeSelection) layoutResult(text *scene.Text2D, height float32) {
	var top, extent float32
	if n := len(s.conflicts); n > 0 {
		half := (height - 20) / 2
		top = max(0, half-float32(s.conflicts[0].Row)*20)
		extent = max(top+float32(s.lines)*20, top+float32(s.conflicts[n-1].Row)*20+20+half)
	}
	if s.firstOffset[0] != top || s.layout.Height != extent {
		s.firstOffset[0] = top
		s.layout.Offsets, s.layout.Height = s.firstOffset[:], extent
		s.layout.Revision++
	}
	text.LineHeight, text.LineLayout = 20, &s.layout
}

func (m *workspaceModel) syncMergeScroll(world *module.Content, control ecs.Entity, tab *sourceTab, restore, reveal bool) bool {
	part, ok := world.FindPart[engineui.ValuePart, scene.Text2D](control)
	if !ok {
		return false
	}
	link := world.Ref[htmlui.ControlText](part)
	area := world.Mut[engineui.Textarea](control)
	if link == nil || area == nil || link.Content.Height <= 0 {
		return false
	}
	text := world.Mut[scene.Text2D](part)
	s := tab.mergeSelection()
	s.layoutResult(text, link.Content.Height)
	width, height, ok := scene.MeasureText2D(text)
	if !ok {
		return false
	}
	scrolls := [2]*scene.UIScroll{m.diffScroll(world, 0), m.diffScroll(world, 1)}
	var sourceMax, sourceHeight float32
	for _, scroll := range scrolls {
		if scroll != nil && (sourceHeight == 0 || scroll.ContentSize[1]-scroll.ViewportSize[1] < sourceMax) {
			sourceHeight = scroll.ViewportSize[1]
			sourceMax = max(0, scroll.ContentSize[1]-sourceHeight)
		}
	}
	resultMax := max(0, height-link.Content.Height)
	resultXMax := max(0, width-link.Content.Width)
	oldX, oldY := tab.ScrollX, tab.ScrollY
	x, y := area.ScrollX, area.ScrollY
	if reveal {
		c := s.conflicts[s.index]
		y = min(resultMax, max(0, s.firstOffset[0]+float32(c.Row)*20+(20-link.Content.Height)/2))
		side := mapMergeScroll(y, resultMax, sourceMax, 0, 0)
		if row := tab.conflictRow(c); row >= 0 {
			side = min(sourceMax, max(0, float32(row)*20+(20-sourceHeight)/2))
		}
		s.sourceAnchor, s.resultAnchor = side, y
		x, tab.ScrollX, tab.ScrollY = 0, 0, -side
	} else if restore {
		x, y = s.resultScroll[0], s.resultScroll[1]
	}
	resultMovedX := !restore && !reveal && x != s.resultScroll[0]
	resultMovedY := !restore && !reveal && y != s.resultScroll[1]
	if resultMovedX {
		tab.ScrollX = -x
	}
	if resultMovedY {
		tab.ScrollY = -mapMergeScroll(y, resultMax, sourceMax, s.resultAnchor, s.sourceAnchor)
	}
	var movedX, movedY bool
	tab.ScrollX, movedX = tab.syncScrollAxis(scrolls, 0, tab.ScrollX, restore || reveal || resultMovedX)
	tab.ScrollY, movedY = tab.syncScrollAxis(scrolls, 1, tab.ScrollY, restore || reveal || resultMovedY)
	if !restore && !reveal {
		if !resultMovedX && tab.ScrollX != oldX {
			x = -tab.ScrollX
		}
		if !resultMovedY && tab.ScrollY != oldY {
			y = mapMergeScroll(-tab.ScrollY, sourceMax, resultMax, s.sourceAnchor, s.resultAnchor)
		}
	}
	changed := movedX || movedY
	x, y = min(max(0, x), resultXMax), min(max(0, y), resultMax)
	if reveal || restore || area.ScrollX != x || area.ScrollY != y {
		area.RestoreScroll(x, y)
		changed = true
	}
	s.resultScroll = [2]float32{x, y}
	if changed && m.app != nil {
		m.app.RequestRender()
	}
	if first := sourceFirstVisibleRow(tab.ScrollY); first != tab.FirstRow {
		tab.FirstRow = first
		m.sourceChanged()
	}
	m.syncMergeGutters(world, control, s)
	return true
}

// Move the hit targets together with their painted arrows. Only crossing a
// virtual window boundary requires rebuilding the visible button list.
func (m *workspaceModel) syncMergeGutters(world *module.Content, entity ecs.Entity, selection *sourceMergeSelection) {
	area := world.Ref[engineui.Textarea](entity)
	size := world.Ref[scene.Size2D](entity)
	if area == nil || size == nil {
		return
	}
	offset := selection.firstOffset[0] - area.ScrollY
	first := sourceFirstVisibleRow(offset)
	window := sourceRowRange{First: first, End: first + int(size.Height)/20 + 32}
	if selection.gutterOffset != offset {
		selection.gutterOffset = offset
		selection.gutterTop = "top:" + strconv.FormatFloat(float64(offset), 'f', -1, 32) + "px"
		for _, id := range [...]string{"sc-merge-gutter-local-track", "sc-merge-gutter-incoming-track"} {
			node, _ := world.HTMLNode(m.surface, id)
			node.SetAttribute("style", selection.gutterTop)
		}
	}
	if selection.gutterWindow != window {
		selection.gutterWindow = window
		m.sourceChanged()
	}
}
