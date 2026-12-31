package workbench

import (
	"strconv"

	"github.com/onix-engine/onix/text"
	htmlui "github.com/onix-engine/onix/ui/html"
)

type dockPane uint8

const (
	dockNone dockPane = iota
	dockTree
	dockTools
	dockEditor
	dockStatus
)

var dockRefs = [...]string{"workspace", "sidebar", "bottom-panel", "editor-panel", "statusbar"}

type dockEdge uint8

const (
	dockCenter dockEdge = iota
	dockLeft
	dockRight
	dockTop
	dockBottom
)

func (e dockEdge) vertical() bool { return e == dockTop || e == dockBottom }
func (e dockEdge) after() bool    { return e == dockRight || e == dockBottom }

const (
	dockUnits   = 10000
	dockGap     = 6
	dockBarSize = 32
)

// A three-pane layout has two cuts. Each takes one pane off an edge
// of the remaining rectangle. Shares are relative to that rectangle.
type dockLayout struct {
	Share [2]uint16
	Order [3]dockPane
	Edge  [2]dockEdge
}

func (l dockLayout) valid() bool {
	var mask int
	for _, p := range l.Order {
		mask |= 1 << p
	}
	return mask == 1<<dockTree|1<<dockTools|1<<dockEditor &&
		l.Edge[0] >= dockLeft && l.Edge[0] <= dockBottom && l.Edge[1] >= dockLeft && l.Edge[1] <= dockBottom &&
		l.Share[0] >= 1000 && l.Share[0] <= 9000 && l.Share[1] >= 1000 && l.Share[1] <= 9000
}

func (l dockLayout) move(source, target dockPane, edge dockEdge) dockLayout {
	if edge == dockCenter {
		for i, pane := range l.Order {
			switch pane {
			case source:
				l.Order[i] = target
			case target:
				l.Order[i] = source
			}
		}
		return l
	}
	// Remove the source and keep the split between the two survivors.
	a, b, cut := l.Order[0], l.Order[1], 0
	if source == a {
		a, b, cut = b, l.Order[2], 1
	} else if source == b {
		b = l.Order[2]
	}
	side, share := l.Edge[cut], l.Share[cut]
	size := uint16(3500)
	if source == dockEditor {
		size = 6500
	}
	if target == dockNone {
		return dockLayout{[2]uint16{size, share}, [3]dockPane{source, a, b}, [2]dockEdge{edge, side}}
	}
	if a == target {
		a, b = b, a
		side = side.opposite()
		share = dockUnits - share
	}
	return dockLayout{[2]uint16{share, size}, [3]dockPane{a, source, b}, [2]dockEdge{side, edge}}
}

func (e dockEdge) opposite() dockEdge {
	return [...]dockEdge{dockCenter, dockRight, dockLeft, dockBottom, dockTop}[e]
}

// The bar belongs to the outer edge of the tools pane, including when
// the pane is the remainder of the second split or temporarily closed.
func (l dockLayout) toolEdge() dockEdge {
	switch dockTools {
	case l.Order[0]:
		return l.Edge[0]
	case l.Order[1]:
		return l.Edge[1]
	default:
		return l.Edge[1].opposite()
	}
}

func (l dockLayout) body(area htmlui.Rect) htmlui.Rect {
	if l.toolEdge().vertical() {
		area.Height -= dockBarSize + dockGap
	} else {
		area.Width -= dockBarSize + dockGap
	}
	return area
}

// A workspace coordinate has a proportional part and a fixed pixel offset.
// Keeping both lets the same cuts drive CSS, previews and resize hit testing.
type dockBox struct {
	pct, px htmlui.Rect
}

func workspaceBox() dockBox {
	return dockBox{pct: htmlui.Rect{Width: 100, Height: 100}}
}

func (b dockBox) bounds(area htmlui.Rect) htmlui.Rect {
	return htmlui.Rect{
		X:      area.X + area.Width*b.pct.X/100 + b.px.X,
		Y:      area.Y + area.Height*b.pct.Y/100 + b.px.Y,
		Width:  area.Width*b.pct.Width/100 + b.px.Width,
		Height: area.Height*b.pct.Height/100 + b.px.Height,
	}
}

// Split off a pane and its divider. A negative size is a fixed pixel extent.
func (b *dockBox) split(edge dockEdge, size int) (pane, gap dockBox) {
	pane, gap = *b, *b
	cut := func(space, part, rail *htmlui.Rect, pixels bool) {
		start, length, pos, extent, divider, width := &space.X, &space.Width, &part.X, &part.Width, &rail.X, &rail.Width
		if edge.vertical() {
			start, length, pos, extent, divider, width = &space.Y, &space.Height, &part.Y, &part.Height, &rail.Y, &rail.Height
		}
		*width = 0
		if pixels {
			*width = dockGap
		}
		*length -= *width
		*extent = *length * float32(max(0, size)) / dockUnits
		if pixels && size < 0 {
			*extent = float32(-size)
		}
		*length -= *extent
		if edge.after() {
			*divider += *length
			*pos = *divider + *width
		} else {
			*divider += *extent
			*start = *divider + *width
		}
	}
	cut(&b.pct, &pane.pct, &gap.pct, false)
	cut(&b.px, &pane.px, &gap.px, true)
	return pane, gap
}

func (b dockBox) style(previous string) string {
	var buf [192]byte
	out := buf[:0]
	fixed := [...]float32{b.px.X, b.px.Width, b.px.Y, b.px.Height}
	for i, percent := range [...]float32{b.pct.X, b.pct.Width, b.pct.Y, b.pct.Height} {
		out = append(out, [...]string{"left:", "width:", "top:", "height:"}[i]...)
		v := fixed[i]
		switch {
		case percent == 0:
			out = strconv.AppendFloat(out, float64(v), 'f', 4, 32)
			out = append(out, "px"...)
		case v == 0:
			out = strconv.AppendFloat(out, float64(percent), 'f', 4, 32)
			out = append(out, '%')
		default:
			out = append(out, "calc("...)
			out = strconv.AppendFloat(out, float64(percent), 'f', 4, 32)
			if v < 0 {
				out = append(out, "% - "...)
				v = -v
			} else {
				out = append(out, "% + "...)
			}
			out = strconv.AppendFloat(out, float64(v), 'f', 4, 32)
			out = append(out, "px)"...)
		}
		out = append(out, ';')
	}
	if previous == string(out) {
		return previous
	}
	return string(out)
}

type dockGrid struct {
	cell   [len(dockRefs)]dockBox
	handle [3]dockBox
	cut    [3]int
}

func (l dockLayout) grid(space dockBox, tree, tools bool) dockGrid {
	visible := [...]bool{false, tree, tools, true}
	g := dockGrid{}
	g.cell[dockNone] = space
	last := 2
	for !visible[l.Order[last]] {
		last--
	}
	barCut := min(1, last)
	if l.Order[0] == dockTools {
		barCut = 0
	}
	for i, p := range l.Order {
		if i == barCut {
			g.cell[dockStatus], _ = space.split(l.toolEdge(), -dockBarSize)
		}
		if !visible[p] {
			continue
		}
		if i == last {
			g.cell[p] = space
			break
		}
		// Give each visible non-editor pane exactly one resize handle.
		h := p
		if h == dockEditor {
			h = l.Order[last]
		}
		g.cut[dockHandles[h].target] = i
		g.cell[p], g.handle[h] = space.split(l.Edge[i], int(l.Share[i]))
	}
	return g
}

type dockLabels struct {
	font   *text.Font
	locale string
	items  [len(dockToolsInfo)]struct{ ref, style string }
	size   int
}

// Rotation leaves the layout box unchanged. Reserve the text advance vertically.
func rotatedStatusStyle(width int) string {
	width = (width + 7) &^ 1
	return "width:" + strconv.Itoa(width) + "px;margin:" + strconv.Itoa(max(0, (width-18)/2)) + "px " + strconv.Itoa((28-width)/2) + "px;"
}

func (m *workspaceModel) renderVerticalLabels(view *htmlui.View) {
	switch m.locale.ID {
	case "zh-CN", "ja", "ko":
		view.Attr("statusbar", "data-vertical", "upright")
		return
	}
	view.Attr("statusbar", "data-vertical", "sideways")
	labels := &m.dock.labels
	f, _ := m.uiFont()
	if f == nil {
		return
	}
	if labels.font != f || labels.size != m.settings.UIFontSize || labels.locale != m.locale.ID {
		labels.font, labels.size, labels.locale = f, m.settings.UIFontSize, m.locale.ID
		face := f.FontFace(float64(labels.size)*13/14, 72)
		for i, tool := range dockToolsInfo {
			if tool.ref == "" {
				continue
			}
			width, _, _ := f.MeasureString(face, m.tr(tool.name))
			labels.items[i].ref = tool.ref + "-label"
			labels.items[i].style = rotatedStatusStyle(width)
		}
		face.Close()
	}
	for _, label := range labels.items {
		if label.ref != "" {
			view.Attr(label.ref, "style", label.style)
		}
	}
}

type workbenchDock struct {
	labels            dockLabels
	styles            [len(dockRefs) + 2]string
	preview, suppress string
	drag              dockDrag
	layout            dockLayout
	consumeInput      bool
}

type dockDrag struct {
	frame              string
	x, y, scale, inset float32
	originX, originY   float32
	companion          dockPane
	source             dockPane
	panel              pencodePanel
	active             bool
}

func (m *workspaceModel) docked() bool {
	return !m.drawer.narrow && m.dock.layout != (dockLayout{})
}

func (m *workspaceModel) dockGrid() dockGrid {
	return m.paneGrid(m.dock.layout, m.bottom.active != pencodePanelClosed, nil, false)
}

var dockHandles = [...]struct {
	ref    string
	target pencodeResizeTarget
}{
	dockTree:  {"sidebar-resize", pencodeResizeSidebar},
	dockTools: {"panel-resize", pencodeResizeBottom},
}

func (m *workspaceModel) renderDock(view *htmlui.View) {
	d := &m.dock
	var g dockGrid
	if groups := m.editorGroups(); groups != nil && groups.main.style != "" {
		g = groups.grid
	} else {
		g = m.dockGrid()
	}
	view.Attr("workspace", "class", "pencode-workspace docked")
	place := func(ref string, i int, cell dockBox) {
		d.styles[i] = cell.style(d.styles[i])
		view.Attr(ref, "style", d.styles[i])
	}
	if !d.layout.toolEdge().vertical() {
		m.renderVerticalLabels(view)
	}
	for p := dockTree; p <= dockStatus; p++ {
		if g.cell[p] != (dockBox{}) {
			place(dockRefs[p], int(p), g.cell[p])
		}
	}
	for p, handle := range dockHandles {
		if g.handle[p] == (dockBox{}) {
			continue
		}
		ref := handle.ref
		place(ref, p+int(dockStatus), g.handle[p])
		class, orientation := "pencode-sidebar-resize", "vertical"
		if d.layout.Edge[g.cut[handle.target]].vertical() {
			class, orientation = "pencode-panel-resize", "horizontal"
		}
		if m.resize.target == handle.target {
			class += " resizing"
		}
		view.Attr(ref, "aria-orientation", orientation)
		view.Attr(ref, "aria-label", m.tr("拖动调整面板大小"))
		view.Attr(ref, "class", class)
	}
}

// Leave room for both inner panes when the two cuts run in parallel.
func (l *dockLayout) sizeCut(area htmlui.Rect, cut int, initial, delta float32, parallel bool) {
	total, minimum := area.Width-dockGap, float32(190)
	if l.Edge[cut].vertical() {
		total, minimum = area.Height-dockGap, 100
	}
	reserve := minimum
	if parallel {
		if cut == 1 {
			total = total*(1-float32(l.Share[0])/dockUnits) - dockGap
		} else {
			reserve = 2*minimum + dockGap
		}
	}
	if total <= 0 {
		return
	}
	low, high := min(.4, minimum/total), max(.45, 1-reserve/total)
	share := max(low, min(high, initial/dockUnits+delta/total))
	l.Share[cut] = uint16(max(1000, min(9000, dockUnits*share+.5)))
}

func (l dockLayout) parallel() bool { return l.Edge[0].vertical() == l.Edge[1].vertical() }

func (m *workspaceModel) resizeDock(area htmlui.Rect, x, y float32) bool {
	l, r := &m.dock.layout, &m.resize
	grid := m.dockGrid()
	cut := grid.cut[r.target]
	edge := l.Edge[cut]
	delta := x - r.origin
	if edge.vertical() {
		delta = y - r.origin
	}
	if edge.after() {
		delta = -delta
	}
	previous := *l
	parallel := l.parallel() && !m.sidebarHidden() && m.bottom.active != pencodePanelClosed
	area = l.body(grid.cell[dockNone].bounds(area))
	l.sizeCut(area, cut, r.size, delta, parallel)
	if parallel && cut == 0 {
		l.sizeCut(area, 1, float32(l.Share[1]), 0, true)
	}
	return previous != *l
}
