package workbench

import (
	"fmt"
	"math"
	"strconv"
)

func (g *codeGraph) render(m *workspaceModel, b *sourceVNodeView) {
	g.paintRevision++
	if g.planeStyle == "" {
		g.planeStyle = fmt.Sprintf("left:%.0fpx;top:%.0fpx;font-size:%.4fpx", g.x, g.y, g.scale*graphLineHeight)
		g.percent = paneSizeStyle(g.percent, "", int(g.scale*100+.5), "%")
	}
	b.open("div", "toolbar", "class", "cg-toolbar", "role", "toolbar", "aria-label", m.tr("代码图谱"))
	m.sourceIcon(b, "icon", "code-graph", "")
	summary := g.status(m)
	b.text("span", "count", summary, "class", "cg-title", "title", summary)
	if !g.scope.fromFiles && len(g.options) > 1 {
		m.sourceIconButton(b, "cg-files", m.tr("选择文件"), "folder-opened", false, "")
	}
	if len(g.scope.paths) > 0 {
		graphToggle(b, "cg-only", m.tr("仅显示所选文件"), g.scope.only)
	}
	if len(g.edges) != 0 || g.scope.full {
		graphToggle(b, "cg-full", m.tr("完整调用链"), g.scope.full)
	}
	if g.selected >= 0 {
		n := &g.nodes[g.selected]
		m.sourceIconButton(b, "cg-open", m.tr("打开文件"), "code", n.file.deleted && g.revision == "", "")
		m.sourceIconButton(b, "cg-close", m.tr("取消选择"), "close", false, "")
	}
	if g.paused {
		b.button("cg-continue", m.tr("继续分析"), "class", "cg-continue")
	}
	if len(g.changes) > 1 {
		m.sourceIconButton(b, "cg-previous", m.tr("上一处变更"), "arrow-up", false, "")
		m.sourceIconButton(b, "cg-next", m.tr("下一处变更"), "arrow-up", false, "cg-next")
	}
	m.sourceIconButton(b, "cg-out", m.tr("缩小界面"), "remove", g.scale <= .25, "")
	b.button("cg-reset", g.percent, "class", "cg-reset", "title", m.tr("重置缩放"))
	m.sourceIconButton(b, "cg-in", m.tr("放大界面"), "add", g.scale >= 2, "")
	m.sourceRefreshButton(b, "cg-refresh", m.tr("刷新"), false, g.output != nil && !g.paused)
	b.close()
	b.open("div", "canvas", "id", "cg-canvas", "class", "cg-canvas")
	if len(g.nodes) == 0 {
		msg := g.message
		if msg == "" {
			if g.output != nil {
				msg = m.tr("正在分析…")
			} else if g.scope.fromFiles {
				msg = m.tr("所选文件没有可显示的变更或符号")
			} else if g.revision != "" {
				msg = m.tr("此提交没有可审查的文本变更")
			} else {
				msg = m.tr("当前仓库没有可审查的文本变更")
			}
		}
		b.text("p", "empty", msg, "class", "cg-empty", "role", "status")
	} else {
		g.renderPlane(m, b)
	}
	b.close()
	b.open("footer", "hint", "class", "cg-hint")
	if len(g.edges) != 0 {
		b.text("span", "up", m.tr("调用者"), "class", "cg-incoming")
		b.text("span", "down", m.tr("调用目标"), "class", "cg-outgoing")
		b.text("span", "ref", m.tr("引用"), "class", "cg-reference")
	}
	b.text("span", "help", m.tr("拖动平移 · 滚轮缩放 · 点击节点高亮关联"), "class", "cg-help")
	b.close()
	for source, h := range g.highlights {
		if h.revision != g.paintRevision {
			delete(g.highlights, source)
		}
	}
}

// One em on the graph plane equals one code row. Zoom changes the actual
// font size so the renderer rasterizes glyphs at the requested resolution.
func graphEm(px int) float64 { return float64(px) / graphLineHeight }

func (g *codeGraph) renderPlane(m *workspaceModel, b *sourceVNodeView) {
	g.layout()
	b.open("div", "plane", "class", "cg-plane", "style", g.planeStyle)
	left, top := -g.x/g.scale, -g.y/g.scale
	right, bottom := left+g.width/g.scale, top+g.height/g.scale
	firstCol, lastCol := int(math.Floor(float64(left/graphPitchX))), int(math.Floor(float64(right/graphPitchX)))
	// Until both arcs reach their maximum height, even the offscreen
	// endpoint affects the curvature of the visible end.
	low, high := int(top)-2*graphArcHeight, int(bottom)+2*graphArcHeight
	clear(g.routes)
	for i := range g.edges {
		e := &g.edges[i]
		a, z := &g.cards[g.nodes[e.from].card], &g.cards[g.nodes[e.to].card]
		if min(a.column, z.column) > lastCol || max(a.column, z.column) < firstCol || float32(max(e.y1, e.y2)) < top || float32(min(e.y1, e.y2)) > bottom {
			continue
		}
		// Coalesce only identical visible portions of offscreen routes.
		if min(e.y1, e.y2) < low || max(e.y1, e.y2) > high {
			if g.routes == nil {
				g.routes = make(map[graphRoute]struct{})
			}
			route := graphRoute{
				from: a.column, to: z.column, lane: e.lane,
				y1: max(low, min(high, e.y1)), y2: max(low, min(high, e.y2)),
				active:    e.from == g.selected || e.to == g.selected,
				direction: e.relativeDirection(g.selected),
				reverse:   e.reverse,
			}
			if _, seen := g.routes[route]; seen {
				continue
			}
			g.routes[route] = struct{}{}
		}
		e.render(b, i, a.column, z.column, g.selected, m.workbenchTheme)
	}
	for col := firstCol; col <= lastCol; col++ {
		ids := g.columns[col]
		for _, id := range ids[g.firstCard(ids, top):] {
			c := &g.cards[id]
			if float32(c.top) >= bottom {
				break
			}
			c.prepare(id)
			if c.style == "" {
				c.style = fmt.Sprintf("left:%.2fem;top:%.2fem;width:%.2fem;height:%.2fem",
					graphEm(col*graphPitchX), graphEm(c.top), graphEm(graphCardWidth), graphEm(c.bottom()-c.top))
			}
			class, role, badge := "cg-card", "变更", "cg-role"
			switch {
			case col == 0 && !c.file.changed:
				role = "当前文件"
			case col == 0:
				badge = "cg-role cg-change"
			case col > 0:
				role, badge = "调用目标", "cg-role cg-outgoing"
			case c.caller:
				role, badge = "调用者", "cg-role cg-incoming"
			default:
				role, badge = "引用", "cg-role cg-reference"
			}
			if c.file.changed {
				class = "cg-card changed"
			}
			if g.selected >= 0 && g.nodes[g.selected].card == id {
				class = "cg-card selected"
				if c.file.changed {
					class = "cg-card changed selected"
				}
			}
			b.openKey("div", uint64(id+1), "id", c.id, "class", class, "style", c.style, "aria-label", c.file.path, "title", c.file.path)
			b.open("div", "head", "class", "cg-head")
			m.sourceFileIcon(b, "file", c.name, false, false)
			b.text("strong", "name", c.name, "class", "cg-title")
			b.text("span", "path", c.dir, "class", "cg-path")
			b.text("span", "role", m.tr(role), "class", badge)
			b.close()
			first := max(0, (int(top)-c.top-graphHeader)/graphLineHeight-1)
			end := min(len(c.slots), (int(bottom)-c.top-graphHeader)/graphLineHeight+2)
			c.window = paneSizeStyle(c.window, "top:", graphHeader/graphLineHeight+first, "em")
			b.open("div", "rows", "class", "cg-rows", "style", c.window)
			for slot := first; slot < end; slot++ {
				pair := c.slots[slot]
				if pair.left != pair.right {
					b.openKey("div", uint64(slot+1), "class", "cg-split")
					g.renderLine(m, b, c, pair.left, 1)
					g.renderLine(m, b, c, pair.right, 2)
					b.close()
				} else {
					g.renderLine(m, b, c, pair.right, uint64(slot+1))
				}
			}
			b.close()
			b.close()
		}
	}
	b.close()
}

// Each visible version shares a single syntax snapshot.
// Key by identity so panning never hashes the contents of a file.
func (g *codeGraph) highlight(m *workspaceModel, file *graphFile, kind sourceDiffKind) *sourceHighlight {
	source := &file.current
	if kind == sourceDeleted {
		source = &file.previous
	}
	if *source == "" {
		return nil
	}
	h := g.highlights[source]
	if h == nil {
		if g.highlights == nil {
			g.highlights = make(map[*string]*sourceHighlight)
		}
		h = &sourceHighlight{}
		g.highlights[source] = h
	}
	h.revision = g.paintRevision
	if h.ready && h.theme == m.syntaxTheme && h.definitions == m.syntaxDefinitions {
		return h
	}
	job := &m.highlightRequest
	if g.pending == nil || job.sourceDoc != g.pending || job.theme != m.syntaxTheme || job.definitions != m.syntaxDefinitions {
		m.ensureSyntaxTheme()
		g.pending = h
		m.submitHighlightJob(pencodeHighlightJob{sourceDoc: g.pending, path: file.path, source: *source, snapshot: true, lineStyles: true})
	}
	return nil
}

func (g *codeGraph) renderLine(m *workspaceModel, b *sourceVNodeView, c *graphCard, index int, key uint64) {
	if index < 0 {
		b.openKey("div", key, "class", "cg-line")
		b.close()
		return
	}
	slot := c.lines[index]
	if slot.node < 0 {
		b.openKey("div", key, "class", "cg-line cg-gap")
		b.text("span", "num", "", "class", "cg-num")
		b.text("span", "indent", c.file.rows[slot.row].text[:slot.end], "class", "cg-text")
		b.text("span", "gap", "...", "class", "cg-text")
		b.close()
		return
	}
	line := c.file.rows[slot.row]
	number := ""
	if slot.start == 0 {
		number = c.numbers[slot.row]
		if number == "" {
			number = strconv.Itoa(line.number)
			c.numbers[slot.row] = number
		}
	}
	text := line.text[slot.start:slot.end]
	class := "cg-line"
	switch {
	case line.kind == sourceDeleted:
		class = "cg-line deleted"
	case line.kind == sourceAdded:
		class = "cg-line added"
	case slot.hit:
		class = "cg-line hit"
	}
	b.openKey("div", key, "class", class)
	b.text("span", "num", number, "class", "cg-num")
	b.open("span", "text", "class", "cg-text")
	if h := g.highlight(m, c.file, line.kind); h != nil && len(h.spans) != 0 {
		h.renderLine(b, text, line.number, slot.start)
	} else {
		b.content(text)
	}
	b.close()
	b.close()
}

// Long routes share a vertical run between bounded, tangent end bends.
const (
	graphArcHeight   = 128
	graphCurvePrefix = "graph-curve/"
	graphArrowRun    = 20
	graphGap         = graphPitchX - graphCardWidth
)

// a and b are the signed horizontal offsets of the anchors from the lane.
// A zero offset connects to the vertical run of a long route instead.
func graphCurveSize(a, b, rise int) (width, height int) {
	return max(0, a, b) - min(0, a, b) + 4, max(rise, -rise) + 12
}

func graphCurveSVG(asset string) []byte {
	var a, b, rise int
	if _, err := fmt.Sscanf(asset, graphCurvePrefix+"%d/%d/%d.svg", &a, &b, &rise); err != nil ||
		min(a, b) < -graphGap || max(a, b) > graphGap || rise < -2*graphArcHeight || rise > 2*graphArcHeight {
		return nil
	}
	width, height := graphCurveSize(a, b, rise)
	mid := 2 - min(0, a, b)
	x1, x2 := mid+a, mid+b
	y1, y2 := 6-min(0, rise), 6+max(0, rise)
	dir := 1
	if b < 0 {
		dir = -1
	}
	tail := x2 - dir*graphArrowRun
	svg := fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d"><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="M%d %d`, width, height, x1, y1)
	if a*b < 0 {
		svg = fmt.Appendf(svg, " C%d %d %d %d %d %d", mid, y1, mid, y2, tail, y2)
	} else {
		// Two quarter ellipses meet with a vertical tangent on a loop.
		// Long routes draw just one of these bends at each end.
		turn := (y1 + y2) / 2
		if a == 0 {
			turn = y1
		} else if b == 0 {
			turn = y2
		}
		if a != 0 {
			svg = fmt.Appendf(svg, " C%d %d %d %d %d %d", mid+a*45/100, y1, mid, y1+(turn-y1)*45/100, mid, turn)
		}
		if b != 0 {
			svg = fmt.Appendf(svg, " C%d %d %d %d %d %d", mid, y2+(turn-y2)*45/100, mid+(tail-mid)*45/100, y2, tail, y2)
		}
	}
	if b == 0 {
		return append(svg, `"/></svg>`...)
	}
	// Continue the same stroke through the arrow. Keeping its wings in
	// this image also gives them the shaft's exact subpixel origin.
	return fmt.Appendf(svg, ` H%d"/><path transform="translate(%d %d) scale(%d 1)" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" d="M-15 -4.2 C-13 -2.2 -10.7 -1.4 -8.2 -.6 Q-6.6 0 -8.2 .6 C-10.7 1.4 -13 2.2 -15 4.2"/></svg>`, x2, x2, y2, dir)
}

func graphCurveImage(x1, x2, mid, y1, y2 int, color string) (style, src string) {
	a, b, rise := x1-mid, x2-mid, y2-y1
	width, height := graphCurveSize(a, b, rise)
	style = fmt.Sprintf("left:%.2fem;top:%.2fem;width:%.2fem;height:%.2fem",
		graphEm(min(x1, x2, mid)-2), graphEm(min(y1, y2)-6), graphEm(width), graphEm(height))
	src = fmt.Sprintf(graphCurvePrefix+"%d/%d/%d.svg?foreground=%s", a, b, rise, color)
	return
}

func (e *graphEdge) route(from, to int, color string) {
	x1, x2 := from*graphPitchX+graphCardWidth, to*graphPitchX
	y1, y2 := e.y1, e.y2
	switch {
	case from == to:
		x2 = x1
		if y1 == y2 {
			y1 -= 6
			y2 += 6
		}
	case from > to:
		x1 -= graphCardWidth
		x2 += graphCardWidth
	}
	if e.reverse {
		x1, x2, y1, y2 = x2, x1, y2, y1
	}
	e.source, e.target = graphEndpointStyle(x1, y1), graphEndpointStyle(x2, y2)
	e.curveColor, e.lead, e.vertical, e.endStyle, e.endSrc = color, "", "", "", ""
	// Keep the texture bounded even when an edge skips columns.
	if max(x1-x2, x2-x1) > graphGap {
		start := x2 - graphGap
		if x1 > x2 {
			start = x2 + graphGap
		}
		e.lead = fmt.Sprintf("left:%.2fem;top:%.2fem;width:%.2fem", graphEm(min(start, x1)), graphEm(y1-1), graphEm(max(start, x1)-min(start, x1)))
		x1 = start
	}
	mid := (x1+x2)/2 + (2*e.lane-7)*6
	switch {
	case x1 == x2:
		mid = x2 + graphArrowRun + 20 + e.lane*10
	case x1 < x2:
		mid -= graphArrowRun / 2
	default:
		mid += graphArrowRun / 2
	}
	distance := max(y2-y1, y1-y2)
	if distance <= 2*graphArcHeight {
		e.curveStyle, e.curveSrc = graphCurveImage(x1, x2, mid, y1, y2, color)
		return
	}
	bend := graphArcHeight
	if y2 < y1 {
		bend = -bend
	}
	e.curveStyle, e.curveSrc = graphCurveImage(x1, mid, mid, y1, y1+bend, color)
	e.endStyle, e.endSrc = graphCurveImage(mid, x2, mid, y2-bend, y2, color)
	e.vertical = fmt.Sprintf("left:%.2fem;top:%.2fem;height:%.2fem", graphEm(mid-1), graphEm(min(y1, y2)+graphArcHeight), graphEm(distance-2*graphArcHeight))
}

func graphEndpointStyle(x, y int) string {
	return fmt.Sprintf("left:%.2fem;top:%.2fem", graphEm(x-5), graphEm(y-5))
}

// Calls between two roots can be discovered from either side. When a
// symbol is selected, show the direction relative to that symbol.
func (e *graphEdge) relativeDirection(selected int) graphDirection {
	switch {
	case e.direction == 0:
		return 0
	case selected == e.to:
		return graphUp
	case selected == e.from || e.direction&graphDown != 0:
		return graphDown
	default:
		return graphUp
	}
}

func (e *graphEdge) render(b *sourceVNodeView, id, from, to, selected int, theme *pencodeTheme) {
	class, token, color := "cg-link cg-reference", "gitDecoration-addedResourceForeground", "81b88b"
	switch e.relativeDirection(selected) {
	case graphUp:
		class, token, color = "cg-link cg-incoming", "scmGraph-foreground1", "46a6ef"
	case graphDown:
		class, token, color = "cg-link cg-outgoing", "scmGraph-foreground3", "e3a15a"
	}
	if theme != nil {
		if hex := theme.variables[token]; len(hex) > 1 {
			color = hex[1:]
		}
	}
	if e.curveStyle == "" || e.curveColor != color {
		e.route(from, to, color)
	}
	b.openKey("div", uint64(id+1)|1<<63, "class", class, "aria-hidden", "true")
	if selected >= 0 && selected != e.from && selected != e.to {
		b.attr("data-faded", "true")
	}
	if e.lead != "" {
		b.text("span", "lead", "", "class", "cg-horizontal", "style", e.lead)
	}
	b.text("img", "curve", "", "class", "cg-curve", "style", e.curveStyle, "src", e.curveSrc, "alt", "")
	if e.vertical != "" {
		b.text("span", "vertical", "", "class", "cg-vertical", "style", e.vertical)
		b.text("img", "end", "", "class", "cg-curve", "style", e.endStyle, "src", e.endSrc, "alt", "")
	}
	b.text("span", "source", "", "class", "cg-endpoint", "style", e.source)
	b.text("span", "target", "", "class", "cg-endpoint", "style", e.target)
	b.close()
}
