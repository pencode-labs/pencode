package workbench

import (
	"cmp"
	"math"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// All coordinates are in unzoomed graph pixels. A region is a half-open
// interval in the file's review rows (including the old side of a diff).
type graphRegion struct {
	start, end, focus, node int
}

type graphCardRow struct {
	row, node, start, end int
	slot                  int32
	hit                   bool
}

// Indices in lines. A blank side is -1, equal indices span both columns.
type graphSlot struct {
	left, right int
}

type graphCard struct {
	numbers                      map[int]string
	file                         *graphFile
	id, name, dir, style, window string
	regions                      []graphRegion
	lines                        []graphCardRow
	slots                        []graphSlot
	column, top, primary         int
	dirty, caller                bool
}

func (g *codeGraph) merge(delta graphDelta) {
	if len(delta.options) != 0 {
		g.options = delta.options
		if delta.choose {
			g.chooseFiles(true)
		} else if len(g.scope.paths) == 0 {
			g.scope.paths = g.options
		}
	}
	if g.files == nil && len(delta.nodes) > 0 {
		g.files = make(map[string]int)
		g.columns = make(map[int][]int)
		g.links = make(map[[4]int]int)
	}
	for _, n := range delta.nodes {
		id := len(g.nodes)
		card, ok := g.files[n.file.path]
		if !ok {
			// Selected files arrive before related files and own the center column.
			card = len(g.cards)
			g.files[n.file.path] = card
			dir, name := path.Split(n.file.path)
			g.cards = append(g.cards, graphCard{file: n.file, column: n.column, primary: id, name: name, dir: dir})
			g.columns[n.column] = append(g.columns[n.column], card)
		}
		n.card = card
		if n.column == 0 && n.file.changed {
			n.change = len(g.changes)
			g.changes = append(g.changes, id)
		}
		g.nodes = append(g.nodes, n)
		c := &g.cards[card]
		// Keep related declarations and use sites visible alongside edits.
		if n.column != 0 || !n.file.changed {
			c.mark(n.focus, id)
			if n.anchor != n.focus {
				c.mark(n.anchor, id)
			}
		}
	}
	for _, r := range delta.changes {
		g.cards[g.nodes[r.node].card].add(r)
	}
	for _, site := range delta.sites {
		from := &g.nodes[site.from]
		c := &g.cards[from.card]
		if site.row < 0 {
			site.row = from.focus
		}
		// Call hierarchy and references can report the same site. Preserve
		// distinct call sites even if they belong to the same function.
		key := [4]int{from.card, site.row, site.offset, site.to}
		index, ok := g.links[key]
		if !ok {
			index = len(g.edges)
			g.links[key] = index
			g.routesOrder = append(g.routesOrder, index)
			// Keep LSP call order for anchors and colors. Review arrows lead
			// away from the diff, breaking ties from definition to use site.
			g.edges = append(g.edges, graphEdge{
				from: site.from, to: site.to, row: site.row, offset: site.offset,
				reverse: from.depth >= g.nodes[site.to].depth,
			})
			c.mark(site.row, site.from)
		}
		if site.direction != 0 {
			g.edges[index].direction |= site.direction
			c.caller = true
		}
	}
	g.dirty = g.dirty || len(delta.nodes)+len(delta.sites)+len(delta.changes) > 0
	g.partial = g.partial || delta.partial
	g.skipped += delta.skipped
	g.paused = delta.paused
	if delta.err != nil {
		g.message = delta.err.Error()
	}
	if delta.done {
		g.stop()
	}
	g.summary = ""
}

func (c *graphCard) add(r graphRegion) {
	c.regions = append(c.regions, r)
	c.dirty = true
}

func (c *graphCard) mark(row, node int) {
	c.add(graphRegion{row, row + 1, row, node})
}

// Union overlapping windows in source order. A folded gap occupies one slot,
// so both line-to-screen lookup and the inverse hit test use the same rows.
func (c *graphCard) arrange() {
	slices.SortFunc(c.regions, func(a, b graphRegion) int {
		// Prefer the full diff over a use site on its first line.
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(b.end, a.end), cmp.Compare(b.focus, a.focus))
	})
	c.lines = c.lines[:0]
	c.slots = c.slots[:0]
	// Review rows are ordered by file, with all removals before additions
	// in each hunk. Hold removals until the matching additions arrive.
	left, limit := 0, 0
	emit := func(right int, full bool) {
		hasLeft := left < limit
		// All removals precede all additions in a replacement. When it
		// spans methods, both halves should select the displayed method.
		node := -1
		if right < len(c.lines) {
			node = c.lines[right].node
		}
		for ; hasLeft || right < len(c.lines); right++ {
			slot := graphSlot{-1, -1}
			if hasLeft {
				slot.left = left
				if node >= 0 {
					c.lines[left].node = node
				}
				c.lines[left].slot = int32(len(c.slots))
				left++
				hasLeft = left < limit && c.lines[left].start != 0
			}
			if right < len(c.lines) {
				slot.right = right
				if full {
					slot.left = right
				}
				c.lines[right].slot = int32(len(c.slots))
			}
			c.slots = append(c.slots, slot)
		}
	}
	flush := func() {
		for left < limit {
			emit(len(c.lines), false)
		}
	}
	end := 0
	for _, r := range c.regions {
		if r.start > end {
			if len(c.lines) > 0 {
				flush()
				text := c.file.rows[end].text
				indent := len(text) - len(strings.TrimLeft(text, " \t"))
				c.lines = append(c.lines, graphCardRow{row: end, node: -1, end: indent})
				emit(len(c.lines)-1, true)
			}
			end = r.start
		}
		for ; end < r.end; end++ {
			first := len(c.lines)
			kind := c.file.rows[end].kind
			columns := graphDiffColumns
			if kind == sourceUnchanged {
				flush()
				columns = graphCodeColumns
			}
			c.wrap(end, r.node, columns)
			if kind == sourceDeleted {
				if left == limit {
					left = first
				}
				limit = len(c.lines)
			} else {
				emit(first, kind == sourceUnchanged)
			}
		}
		if r.focus >= 0 {
			c.markSlots(r.focus, r.node)
		}
	}
	flush()
	c.dirty = false
	c.style = ""
}

func (c *graphCard) markSlots(row, node int) {
	for slot := c.segment(row, 0); slot < len(c.lines) && c.lines[slot].row == row; slot++ {
		c.lines[slot].node, c.lines[slot].hit = node, true
	}
}

// A slot is one visual line. Byte ranges preserve the original source and
// syntax spans, including tokens that cross a wrap boundary.
func (c *graphCard) wrap(row, node, columns int) {
	text := c.file.rows[row].text
	for start := 0; ; {
		end, col, boundary := len(text), 0, 0
		for i, r := range text[start:] {
			next := sourceNextColumn(col, r)
			if next > columns {
				end = start + i
				if boundary > start {
					end = boundary
				}
				break
			}
			col = next
			if col >= columns/2 {
				switch r {
				case ' ', '\t', ',', ';', '(', '[', '.':
					boundary = start + i + 1
				}
			}
		}
		c.lines = append(c.lines, graphCardRow{row: row, node: node, start: start, end: end})
		if end == len(text) {
			return
		}
		start = end
	}
}

func (c *graphCard) bottom() int {
	return c.top + graphHeader + len(c.slots)*graphLineHeight + 10
}

func (c *graphCard) segment(row, offset int) int {
	return sort.Search(len(c.lines), func(i int) bool {
		line := c.lines[i]
		return line.row > row || line.row == row && (line.end > offset || line.end == 0)
	})
}

func (c *graphCard) lineY(row int) int {
	return c.anchorY(row, 0)
}

func (c *graphCard) anchorY(row, offset int) int {
	i := c.segment(row, offset)
	slot := len(c.slots)
	if i < len(c.lines) {
		slot = int(c.lines[i].slot)
	}
	return c.top + graphHeader + slot*graphLineHeight + graphLineHeight/2
}

// Batch streamed deltas into one layout before drawing or hit testing.
func (g *codeGraph) layout() {
	if !g.dirty {
		return
	}
	for _, ids := range g.columns {
		top := 0
		for _, id := range ids {
			c := &g.cards[id]
			if c.dirty {
				c.arrange()
			}
			if c.top != top {
				c.top, c.style = top, ""
			}
			top = c.bottom() + 60
		}
	}
	for i := range g.edges {
		e := &g.edges[i]
		a, z := &g.nodes[e.from], &g.nodes[e.to]
		y1, y2 := g.cards[a.card].anchorY(e.row, e.offset), g.cards[z.card].anchorY(z.anchor, z.anchorOffset)
		if e.y1 != y1 || e.y2 != y2 {
			e.y1, e.y2, e.curveStyle = y1, y2, ""
		}
	}
	g.assignLanes()
	g.dirty = false
}

// Route overlapping intervals on separate tracks in each column gap.
// Outer loops get the most space. Reuse tracks once an interval ends.
func (g *codeGraph) assignLanes() {
	column := func(id int) int { return g.cards[g.nodes[id].card].column }
	slices.SortFunc(g.routesOrder, func(i, j int) int {
		a, b := &g.edges[i], &g.edges[j]
		return cmp.Or(
			cmp.Compare(min(column(a.from), column(a.to)), min(column(b.from), column(b.to))),
			cmp.Compare(min(a.y1, a.y2), min(b.y1, b.y2)),
			cmp.Compare(max(a.y1, a.y2), max(b.y1, b.y2)),
			cmp.Compare(i, j))
	})
	var gap int
	var loops [5]int
	var across [8]int
	for _, id := range g.routesOrder {
		e := &g.edges[id]
		a, b := column(e.from), column(e.to)
		if x := min(a, b); x != gap {
			clear(loops[:])
			clear(across[:])
			gap = x
		}
		tracks := across[:]
		if a == b {
			tracks = loops[:]
		}
		first, last := min(e.y1, e.y2), max(e.y1, e.y2)
		reverse := a == b || (a < b) == (e.y1 < e.y2)
		lane := 0
		for i := range tracks {
			if reverse {
				i = len(tracks) - 1 - i
			}
			if tracks[i] <= first {
				lane = i
				break
			}
			if tracks[i] < tracks[lane] {
				lane = i
			}
		}
		tracks[lane] = last + 8
		if lane != e.lane {
			e.lane, e.curveStyle = lane, ""
		}
	}
}

func (g *codeGraph) firstCard(ids []int, top float32) int {
	return sort.Search(len(ids), func(i int) bool { return float32(g.cards[ids[i]].bottom()) > top })
}

func (g *codeGraph) hit(x, y float32) (int, int) {
	g.layout()
	x, y = (x-g.x)/g.scale, (y-g.y)/g.scale
	column := int(math.Floor(float64(x / graphPitchX)))
	x -= float32(column * graphPitchX)
	ids := g.columns[column]
	i := g.firstCard(ids, y)
	if i == len(ids) || x >= graphCardWidth {
		return -1, -1
	}
	c := &g.cards[ids[i]]
	local := int(y) - c.top
	if y < float32(c.top) {
		return -1, -1
	}
	if local >= graphHeader {
		if slot := (local - graphHeader) / graphLineHeight; slot < len(c.slots) {
			pair := c.slots[slot]
			index := pair.right
			if index < 0 || pair.left >= 0 && x < graphCardWidth/2 {
				index = pair.left
			}
			line := c.lines[index]
			if line.node >= 0 {
				return line.node, line.row
			}
		}
	}
	return c.primary, g.nodes[c.primary].focus
}

func (c *graphCard) prepare(id int) {
	if c.id == "" {
		c.id = "cg-node-" + strconv.Itoa(id)
		c.numbers = make(map[int]string)
	}
}
