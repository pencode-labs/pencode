package workbench

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/text/piecetree"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/lsp"
)

const (
	graphCardWidth   = 800
	graphPitchX      = graphCardWidth + 180
	graphCodeColumns = (graphCardWidth - 72) / 8
	graphHeader      = 60
	graphLineHeight  = 20
)

// Symbols remain distinct for LSP traversal and change navigation. The canvas
// groups them into file cards, with a separate anchor for each use site.
type graphNode struct {
	file                       *graphFile
	name                       string
	focus, anchor, column      int
	card, change, anchorOffset int
	depth                      uint32
}

type graphEdge struct {
	source, target        string
	curveStyle, curveSrc  string
	endStyle, endSrc      string
	lead, vertical        string
	curveColor            string
	from, to, row, offset int
	y1, y2, lane          int
	direction             graphDirection
	reverse               bool
}

type graphRoute struct {
	from, to, y1, y2, lane int
	direction              graphDirection
	active, reverse        bool
}

type codeGraph struct {
	picker                                  *graphPicker
	cancel                                  context.CancelFunc
	highlights                              map[*string]*sourceHighlight
	pending                                 *sourceHighlight
	output                                  chan graphDelta
	resume                                  chan struct{}
	columns                                 map[int][]int
	links                                   map[[4]int]int
	files                                   map[string]int
	routes                                  map[graphRoute]struct{}
	message, summary, planeStyle, percent   string
	locale, revision                        string
	options                                 []string
	nodes                                   []graphNode
	cards                                   []graphCard
	changes                                 []int
	edges                                   []graphEdge
	routesOrder                             []int
	scope                                   graphScope
	paintRevision                           uint64
	selected, focus, skipped, change        int
	x, y, width, height, scale              float32
	pressX, pressY, originX, originY        float32
	dragging, moved, partial, paused, dirty bool
}

func (m *workspaceModel) openFileGraph(project *pencodeProject, files ...string) {
	m.activateProject(project)
	m.openCodeGraph(project.Path, "", graphScope{paths: files, fromFiles: true})
}

func (m *workspaceModel) openCodeGraph(root, revision string, scope graphScope) {
	files := scope.paths
	s := m.sourceState()
	if m.projectPath == "" || s.modal() || m.closing.action != pencodeCloseNone {
		return
	}
	m.cancelFileOpens()
	m.dismissLanguagePanel()
	m.dismissLanguageContext()
	m.findOpen = false
	m.clearFindCache()
	key := "code-graph"
	if scope.group != "" {
		key += ":" + scope.group + ":" + revision + ":" + root + "//" + files[0]
	} else if revision != "" {
		key += ":" + revision + ":" + root
	} else if len(files) > 0 {
		key += ":file:" + strings.Join(files, "//")
	}
	for _, tab := range s.Tabs {
		if tab.Key == key {
			m.selectEditorTab(pencodeEditorTab{source: tab})
			return
		}
	}
	tab := &sourceTab{Key: key, Kind: "code-graph", Root: root, Revision: revision, Path: m.tr("代码图谱"), graph: &codeGraph{scope: scope}}
	if revision != "" {
		tab.Path += " · " + revision[:min(8, len(revision))]
	}
	if len(files) > 0 {
		tab.Path += " · " + filepath.Base(files[0])
		if scope.group == "staged" {
			tab.Path += " · staged"
		}
		if len(files) > 1 {
			tab.Path += fmt.Sprintf(" +%d", len(files)-1)
		}
	}
	s.Tabs = append(s.Tabs, tab)
	m.selectEditorTab(pencodeEditorTab{source: tab})
	m.startCodeGraph(tab)
}

func (g *codeGraph) stop() {
	if g.cancel != nil {
		g.cancel()
	}
	g.cancel, g.output, g.resume = nil, nil, nil
}

func (m *workspaceModel) startCodeGraph(tab *sourceTab) {
	g := tab.graph
	g.stop()
	*g = codeGraph{scope: g.scope, revision: tab.Revision, selected: -1, width: g.width, height: g.height}
	g.reset()
	s := m.sourceState()
	if tab.Root == "" {
		tab.Root = s.Snapshot.Repository.Root
		if tab.Root == "" {
			g.message = s.RepositoryError
			if g.message == "" {
				g.message = m.tr("正在分析…")
			}
			return
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	g.cancel, g.output, g.resume = cancel, make(chan graphDelta, 8), make(chan struct{}, 1)
	b := &graphScan{sourceRepository: sourceRepository{Context: ctx, Root: tab.Root, Backend: m.backend}, project: m.projectPath, scope: g.scope, revision: tab.Revision, output: g.output, resume: g.resume, wake: m.backgroundWake()}
	if g.scope.fromFiles {
		for _, name := range g.scope.paths {
			if current := m.files[name]; current != nil && current.Dirty {
				if b.drafts == nil {
					b.drafts = make(map[string]piecetree.Snapshot)
				}
				b.drafts[name] = current.snapshot()
			}
		}
	}
	if m.languages != nil {
		for _, server := range m.languages.servers {
			b.launches = append(b.launches, m.languageLaunch(server))
		}
	}
	go b.run()
}

func (g *codeGraph) reset() {
	g.scale = min(1, max(.5, (g.width-32)/graphCardWidth), max(.85, (g.width-32)/(graphPitchX+graphCardWidth)))
	g.x, g.y = (g.width-graphCardWidth*g.scale)/2, 32
	g.planeStyle = ""
}

func (g *codeGraph) zoom(scale, x, y float32) {
	scale = min(2, max(.25, scale))
	if scale == g.scale {
		return
	}
	ratio := scale / g.scale
	g.x, g.y = x-(x-g.x)*ratio, y-(y-g.y)*ratio
	g.scale = scale
	g.planeStyle = ""
}

func (g *codeGraph) selectNode(id int) {
	if id < 0 {
		g.selected = -1
		return
	}
	g.selectRow(id, g.nodes[id].focus)
}

func (g *codeGraph) selectRow(id, row int) {
	g.selected = id
	if id < 0 {
		return
	}
	n := &g.nodes[id]
	g.focus = row
	if n.column == 0 {
		g.change = n.change
	}
}

func (m *workspaceModel) graphAction(tab *sourceTab, action string) {
	g := tab.graph
	if g.picker != nil {
		g.picker.action(m, tab, action)
		return
	}
	switch action {
	case "files":
		g.chooseFiles(false)
	case "only":
		g.scope.only = !g.scope.only
		m.startCodeGraph(tab)
	case "full":
		g.scope.full = !g.scope.full
		m.startCodeGraph(tab)
	case "refresh":
		m.startCodeGraph(tab)
	case "continue":
		if g.paused {
			g.paused = false
			g.resume <- struct{}{}
		}
	case "in":
		g.zoom(g.scale*1.2, g.width/2, g.height/2)
	case "out":
		g.zoom(g.scale/1.2, g.width/2, g.height/2)
	case "reset":
		g.reset()
		g.change = 0
	case "previous", "next":
		ids := g.changes
		if len(ids) < 2 {
			return
		}
		step := 1
		if action == "previous" {
			step = -1
		}
		g.selectNode(ids[(g.change+step+len(ids))%len(ids)])
		g.x = (g.width - graphCardWidth*g.scale) / 2
		g.layout()
		c := &g.cards[g.nodes[g.selected].card]
		g.y = 32 - float32(max(c.top, c.lineY(g.focus)-graphHeader-graphLineHeight*2))*g.scale
		g.planeStyle = ""
	case "close":
		g.selectNode(-1)
	case "open":
		if g.selected < 0 {
			return
		}
		n := &g.nodes[g.selected]
		if tab.Revision != "" {
			m.openGraphDiff(tab, n.file, n.file.rows[g.focus])
			return
		}
		if n.file.deleted {
			return
		}
		uri := lsp.FileURI(filepath.Join(tab.Root, filepath.FromSlash(n.file.path)))
		row := g.focus
		for row < len(n.file.rows) && n.file.rows[row].kind == sourceDeleted {
			row++
		}
		line := 0
		if row < len(n.file.rows) {
			line = n.file.rows[row].number - 1
		} else if g.focus > 0 {
			line = n.file.rows[g.focus-1].number - 1
		}
		pos := lsp.Position{Line: line}
		m.navigateLanguageLocation(m.fontResources, lsp.Location{URI: uri, Range: lsp.Range{Start: pos, End: pos}}, nil)
	}
}

// Reopen the immutable pair shown in the graph, including removed files
// and unchanged callers that may no longer exist in the working tree.
func (m *workspaceModel) openGraphDiff(tab *sourceTab, file *graphFile, line graphLine) {
	s := m.sourceState()
	key := "git-history:" + tab.Root + ":" + tab.Revision + ":" + file.path
	reveal := func(diff *sourceTab) {
		side := 1
		if line.kind == sourceDeleted {
			side = 0
		}
		if offsets := diff.LineLayouts[side].Offsets; line.number > 0 && line.number <= len(offsets) {
			diff.ScrollY = min(0, 3*graphLineHeight-offsets[line.number-1])
			diff.FirstRow = sourceFirstVisibleRow(diff.ScrollY)
		}
	}
	for _, existing := range s.Tabs {
		if existing.Key == key && existing.textDiff() {
			reveal(existing)
			m.selectEditorTab(pencodeEditorTab{source: existing})
			return
		}
	}
	s.cancelRefresh()
	if s.Done != nil {
		return
	}
	r := sourceRepository{Root: tab.Root, Backend: m.backend, Context: s.Context}
	s.Selection++
	m.sourceJob(sourceQuery, func() sourceResult {
		diff := &sourceTab{Key: key, Root: tab.Root, Revision: tab.Revision, Path: file.path, PreviousPath: file.previousPath, Kind: "history", Preview: true}
		_, err := r.compareFile(diff, file.previous, file.current)
		reveal(diff)
		return sourceResult{Tab: diff, Err: err}
	})
}

func (m *workspaceModel) updateCodeGraph(world *module.Content, state *input.State, tab *sourceTab) {
	g, s := tab.graph, m.sourceState()
	if tab.Root == "" && (s.Snapshot.Repository.Root != "" || s.RepositoryError != "" && g.message != s.RepositoryError) {
		m.startCodeGraph(tab)
		m.sourceChanged()
	}
	dirty := false
	for range cap(g.output) {
		select {
		case delta := <-g.output:
			g.merge(delta)
			if delta.choose {
				// Mount the dialog outside the disabled workspace fieldset.
				m.sourceChanged()
			}
			dirty = true
			continue
		default:
		}
		break
	}
	if world == nil {
		return
	}
	if g.picker != nil && g.picker.syncScroll(m, world) {
		m.refreshRegion(world, pencodeRefreshGraphPicker)
	}
	canvas, ok := world.HTMLNode(m.surface, "cg-canvas")
	rect, visible := canvas.Bounds()
	if ok && visible && rect.Width > 0 && rect.Height > 0 {
		if g.width != rect.Width || g.height != rect.Height {
			first := g.width == 0
			g.x += (rect.Width - g.width) / 2
			if rect.Height < g.height && g.selected >= 0 {
				g.layout()
				c := &g.cards[g.nodes[g.selected].card]
				bottom := g.y + float32(min(c.bottom(), c.lineY(g.focus)+2*graphLineHeight))*g.scale
				g.y -= max(0, bottom-rect.Height+8)
			}
			g.width, g.height = rect.Width, rect.Height
			g.planeStyle = ""
			if first {
				g.reset()
			}
			dirty = true
		}
		if g.picker == nil && state != nil && m.graphPointer(g, rect, state) {
			dirty = true
		}
	}
	if dirty {
		m.refreshRegion(world, pencodeRefreshCodeGraph)
	}
}

func (m *workspaceModel) graphPointer(g *codeGraph, rect htmlui.Rect, state *input.State) bool {
	p := state.Pointer()
	if !p.Down && !p.Released {
		g.dragging = false
	}
	if p.WheelY == 0 && !p.Pressed && !g.dragging {
		return false
	}
	s := m.sourceState()
	if s.modal() || s.MenuOpen || s.BranchMenuOpen || m.settingsOpen || m.quickOpen || m.findOpen || m.closing.action != pencodeCloseNone || m.fileContext.open || m.languageUI.contextOpen || m.tabContext.open || m.folderSearch.open || m.market != nil && m.market.open {
		g.dragging = false
		return false
	}
	z := max(float32(m.settings.Zoom)/100, .01)
	x, y := p.X/z-rect.X, p.Y/z-rect.Y
	if p.WheelY != 0 && languageRectContains(rect, p.X/z, p.Y/z) {
		g.zoom(g.scale*float32(math.Pow(1.2, float64(min(20, max(-20, p.WheelY))))), x, y)
		state.ConsumePointerWheel()
		return true
	}
	if p.Pressed && languageRectContains(rect, p.PressX/z, p.PressY/z) {
		g.dragging, g.moved = true, false
		g.pressX, g.pressY = p.PressX/z-rect.X, p.PressY/z-rect.Y
		g.originX, g.originY = g.x, g.y
	}
	if !g.dragging {
		return false
	}
	g.dragging = !p.Released
	dx, dy := x-g.pressX, y-g.pressY
	if !g.moved && dx*dx+dy*dy <= 9 {
		if p.Released {
			g.selectRow(g.hit(x, y))
		}
		return p.Released
	}
	g.moved = true
	if g.x == g.originX+dx && g.y == g.originY+dy {
		return false
	}
	g.x, g.y = g.originX+dx, g.originY+dy
	g.planeStyle = ""
	return true
}

func (g *codeGraph) status(m *workspaceModel) string {
	if g.summary == "" || g.locale != m.locale.ID {
		g.locale = m.locale.ID
		if g.scope.fromFiles {
			g.summary = fmt.Sprintf(m.tr("%s · %d 个节点 · %d 条关联"), strings.Join(g.scope.paths, ", "), len(g.cards), len(g.edges))
		} else {
			g.summary = fmt.Sprintf(m.tr("%d 个变更 · %d 个节点 · %d 条关联"), len(g.changes), len(g.cards), len(g.edges))
		}
		if g.partial {
			g.summary += " · " + m.tr("部分符号缺少 LSP 信息")
		}
		if g.skipped != 0 {
			g.summary += " · " + fmt.Sprintf(m.tr("已跳过 %d 个文件"), g.skipped)
		}
	}
	return g.summary
}
