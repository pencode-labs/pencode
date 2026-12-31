package workbench

import (
	"slices"
	"strconv"

	"github.com/onix-engine/onix/html/markup"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
)

// Keys survive project switches and asynchronous restoration of extension tabs.
type editorPaneID struct {
	File  string `json:"file,omitempty"`
	Owner string `json:"owner,omitempty"`
	ID    string `json:"id,omitempty"`
}

func (tab pencodeEditorTab) paneID() editorPaneID {
	if tab.surface != nil {
		return editorPaneID{Owner: tab.surface.owner, ID: tab.surface.ui.ID}
	}
	if tab.source != nil {
		return editorPaneID{ID: tab.source.Key}
	}
	return editorPaneID{File: tab.path}
}

type editorPaneState struct {
	editorPaneID
	Share  uint16   `json:"share"`
	Edge   dockEdge `json:"edge"`
	Target dockPane `json:"target,omitempty"`
}

type editorGroups struct {
	byID                    map[editorPaneID]*editorPane
	resize                  *editorPane
	panes                   []*editorPane
	main                    editorPane
	grid                    dockGrid
	origin, initial, extent float32
}

type editorPane struct {
	paint                                         *pencodeHighlightCacheEntry
	tab                                           pencodeEditorTab
	style, body, ref, grip, rail, code, railStyle string
	editorPaneState
	box  dockBox
	key  uint64
	seen bool
}

func (m *workspaceModel) editorGroups() *editorGroups {
	if m.drawer.narrow {
		return nil
	}
	return m.storedView(m.activeProjectState()).editors
}

func (g *editorGroups) add(state editorPaneState) *editorPane {
	if g.byID == nil {
		g.byID = make(map[editorPaneID]*editorPane)
		g.main.init("main")
	}
	p := &editorPane{editorPaneState: state}
	p.init(strconv.FormatUint(editorTabSequence.Add(1), 10))
	g.byID[state.editorPaneID] = p
	g.panes = append(g.panes, p)
	return p
}

func (p *editorPane) init(suffix string) {
	p.ref = "editor-group-" + suffix
	p.grip = p.ref + "-grip"
	p.rail = p.ref + "-rail"
	p.code = p.ref + "-code"
	p.key = componentKey(p.ref)
}

func (g *editorGroups) remove(i int) {
	p := g.panes[i]
	delete(g.byID, p.editorPaneID)
	g.panes = slices.Delete(g.panes, i, i+1)
	if g.resize == p {
		g.resize = nil
	}
}

func (p *editorPane) place(box, rail dockBox) {
	if p.box == box && p.style != "" {
		return
	}
	p.box = box
	p.style = box.style(p.style)
	if rail != (dockBox{}) {
		p.railStyle = rail.style(p.railStyle)
	}
	box.px.Y += 36
	box.px.Height -= 36
	p.body = box.style(p.body)
}

// Outer tabs take an edge of the whole workspace before the file tree,
// tool panel and status bar. Local drops only divide the target panel.
func (m *workspaceModel) paneGrid(layout dockLayout, tools bool, skip *editorPane, place bool) dockGrid {
	space := workspaceBox()
	g := m.editorGroups()
	tree := !m.sidebarHidden()
	if g == nil {
		return layout.grid(space, tree, tools)
	}
	cut := func(p *editorPane, area *dockBox) {
		box, rail := area.split(p.Edge, int(p.Share))
		if place {
			p.place(box, rail)
		}
	}
	for i := len(g.panes) - 1; i >= 0; i-- {
		if p := g.panes[i]; p != skip && p.seen && p.Target == dockNone {
			cut(p, &space)
		}
	}
	grid := layout.grid(space, tree, tools)
	for _, p := range g.panes {
		if p == skip || !p.seen || p.Target == dockNone {
			continue
		}
		target := p.Target
		if grid.cell[target] == (dockBox{}) {
			target = dockEditor
		}
		cut(p, &grid.cell[target])
	}
	if place {
		g.main.place(grid.cell[dockEditor], dockBox{})
	}
	return grid
}

// The focused document keeps the native editor, including its history and LSP.
func (m *workspaceModel) arrangeEditors(tabs []orderedEditorTab, view *htmlui.View) *editorGroups {
	g := m.editorGroups()
	if g == nil {
		return nil
	}
	for _, p := range g.panes {
		p.seen = false
	}
	var first, main pencodeEditorTab
	var focus *editorPane
	for _, item := range tabs {
		tab := item.tab
		id := tab.paneID()
		if p := g.byID[id]; p != nil {
			p.tab, p.seen = tab, true
			if m.isCurrentTab(tab) {
				focus = p
			}
			continue
		}
		if first == (pencodeEditorTab{}) {
			first = tab
		}
		if m.isCurrentTab(tab) {
			main, focus = tab, &g.main
		} else if id == g.main.editorPaneID && focus != &g.main {
			main = tab
		}
	}
	// Let the innermost pane fill an empty strip. Keep its split if it
	// belongs to an extension or the saved main tab is still loading.
	keepSplit := false
	if first == (pencodeEditorTab{}) && len(tabs) > 0 {
		restoring := len(tabs) == 1 && g.main.tab == (pencodeEditorTab{}) ||
			g.main.ID != "" && g.main.tab.paneID() != g.main.editorPaneID
		for i := len(g.panes) - 1; i >= 0; i-- {
			if p := g.panes[i]; p.seen {
				first = p.tab
				if focus == p {
					focus = &g.main
				}
				keepSplit = restoring || p.Owner != ""
				if keepSplit {
					p.seen, p.tab = false, pencodeEditorTab{}
				} else {
					g.remove(i)
				}
				break
			}
		}
	}
	if g.resize != nil && !g.resize.seen {
		g.resize = nil
	}
	visible := false
	for i := 0; i < len(g.panes); {
		p := g.panes[i]
		if !p.seen {
			// A reopened extension binds a new surface to the same owner and UI ID.
			if p.tab.surface != nil {
				p.tab = pencodeEditorTab{}
			} else if p.tab != (pencodeEditorTab{}) {
				g.remove(i)
				continue
			}
		} else if first != (pencodeEditorTab{}) {
			visible = true
		}
		i++
	}
	if len(g.panes) == 0 {
		m.storedView(m.activeProjectState()).editors = nil
		return nil
	}
	if !visible {
		g.main.style = ""
		g.main.tab = pencodeEditorTab{}
		return nil
	}
	if main == (pencodeEditorTab{}) {
		main = first
	}
	g.main.tab = main
	if !keepSplit {
		g.main.editorPaneID = main.paneID()
	}
	if m.dock.layout == (dockLayout{}) {
		m.dock.layout = m.currentDock(m.fontResources, m.dockBounds(m.fontResources, dockNone))
	}
	g.grid = m.paneGrid(m.dock.layout, m.bottom.active != pencodePanelClosed, nil, true)
	if focus == nil {
		focus = &g.main
	}
	view.Attr("editor-panel", "data-groups", "")
	view.Attr("editor-tab-row", "style", g.main.style)
	view.Attr("editor-live", "style", focus.body)
	return g
}

func (m *workspaceModel) isCurrentTab(t pencodeEditorTab) bool {
	if s := m.actions.ui.editor; s != nil {
		return s == t.surface
	}
	if key := m.sourceState().Active; key != "" {
		return t.source != nil && t.source.Key == key
	}
	return t.path != "" && t.path == m.activePath
}

func (m *workspaceModel) surfacePane(s *pencodeExtensionSurface) *editorPane {
	if g := m.editorGroups(); g != nil && g.main.style != "" {
		if g.main.tab.surface == s {
			return &g.main
		}
		if p := g.byID[editorPaneID{Owner: s.owner, ID: s.ui.ID}]; p != nil && p.tab.surface == s {
			return p
		}
	}
	return nil
}

type editorPaneProps struct {
	Pane                                   *editorPane
	Document                               *pencodeCustomDocument
	Definition                             *htmlui.Definition[*pencodeCustomDocument, struct{}]
	Style, Rail, Message, Image, CodeStyle string
	Header                                 tabProps
	Main, Active                           bool
}

func newEditorPaneDefinition(content *module.Content, tab *htmlui.Definition[tabProps, struct{}]) (*htmlui.Definition[editorPaneProps, struct{}], error) {
	template, err := htmlui.BuildTemplate(func(b *markup.Builder) {
		b.Open("div", "class", "pencode-editor-panes")
		b.Open("section", "data-ref", "group", "class", "pencode-editor-group")
		b.Open("div", "data-ref", "header", "class", "pencode-tab-row")
		b.Element("div", "data-ref", "tabs", "class", "pencode-tabs", "role", "tablist")
		b.Open("button", "type", "button", "tabindex", "-1", "data-ref", "grip", "class", "pencode-dock-grip")
		b.Element("img", "data-ref", "grip-icon", "alt", "")
		b.End()
		b.End()
		b.Open("div", "data-ref", "body", "class", "pencode-group-body")
		b.Element("textarea", "data-ref", "code", "class", "pencode-editor", "readonly", "", "wrap", "soft", "spellcheck", "false")
		b.Element("div", "data-ref", "compare", "class", "sc-workspace")
		b.Element("img", "data-ref", "image", "class", "pencode-group-image")
		b.Open("section", "data-ref", "custom", "class", "pencode-custom-editor")
		b.Element("p", "data-ref", "custom-editor-status", "role", "status")
		b.Element("div", "data-ref", "custom-editor-content", "class", "pencode-custom-editor-content")
		b.End()
		b.End()
		b.End()
		b.Element("div", "data-ref", "rail", "class", "pencode-group-rail", "role", "separator")
		b.End()
	})
	if err != nil {
		return nil, err
	}
	return content.Define[editorPaneProps, struct{}](template, "", module.ContentBehavior[editorPaneProps, struct{}]{
		Render: func(c module.ContentRenderContext[editorPaneProps, struct{}], v *htmlui.View) {
			props := c.Props
			p := props.Pane
			v.Attr("group", "id", p.ref)
			v.Attr("group", "style", props.Style)
			setPanelVisible(v, "header", !props.Main)
			setPanelVisible(v, "rail", !props.Main)
			if !props.Main {
				v.AppendComponentChild("tabs", p.key, tab, props.Header, struct{}{})
				v.Attr("grip", "id", p.grip)
				v.Attr("grip", "title", props.Header.Model.tr("拖到工作区边缘停靠，拖回主标签栏或主编辑区中央合并"))
				v.Attr("grip-icon", "src", props.Header.Model.themedIcon("icons/gripper.svg", "icon.foreground"))
				v.Attr("rail", "id", p.rail)
				v.Attr("rail", "style", props.Rail)
				orientation := "vertical"
				if p.Edge.vertical() {
					orientation = "horizontal"
				}
				v.Attr("rail", "aria-orientation", orientation)
				v.Attr("rail", "aria-label", props.Header.Model.tr("拖动调整面板大小"))
			}
			show := !props.Active && p.tab.surface == nil
			setPanelVisible(v, "body", show)
			if !show {
				return
			}
			custom := props.Document != nil || props.Message != ""
			setPanelVisible(v, "image", props.Image != "")
			setPanelVisible(v, "custom", custom)
			setPanelVisible(v, "code", p.tab.source == nil && !custom && props.Image == "")
			setPanelVisible(v, "compare", p.tab.source != nil)
			switch {
			case props.Image != "":
				v.Attr("image", "src", props.Image)
				v.Attr("image", "alt", props.Header.Name)
			case custom:
				props.Header.Model.mountCustomDocument(v, props.Document, props.Message)
			case p.tab.source != nil:
				b := sourceVNodeView{prefix: p.ref + "-"}
				b.reset()
				props.Header.Model.renderSourceTab(&b, p.tab.source)
				v.Keyed("compare", b.nodes())
			default:
				v.Attr("code", "id", p.code)
				v.Attr("code", "style", props.CodeStyle)
				v.Attr("code", "aria-label", props.Header.Name)
			}
		},
	})
}

func (m *workspaceModel) syncEditorPanes(world *module.Content) {
	g := m.editorGroups()
	m.pollPaneHighlight(g)
	if g == nil || g.main.style == "" {
		return
	}
	for i := -1; i < len(g.panes); i++ {
		p := &g.main
		if i >= 0 {
			p = g.panes[i]
			if !p.seen {
				continue
			}
		}
		if p.tab.path == "" || m.isCurrentTab(p.tab) {
			p.paint = nil
			continue
		}
		file := p.tab.file(m)
		ctrl, ok := world.HTMLControl(m.surface, p.code)
		if !ok || !file.text() || m.customDocuments[file] != nil {
			continue
		}
		text, ok := world.FindPart[engineui.ValuePart, scene.Text2D](ctrl)
		if !ok {
			continue
		}
		value := m.bindCodeText(world, ctrl, text, file)
		field := world.Ref[engineui.TextField](ctrl)
		if field == nil || value == nil {
			continue
		}
		if field.Buffer != &file.buffer || field.Text() != file.snapshot() {
			f := world.Mut[engineui.TextField](ctrl)
			f.Buffer, f.Source, f.Value = &file.buffer, file.snapshot(), ""
			if area := world.Mut[engineui.Textarea](ctrl); area != nil {
				area.RestoreScroll(file.editorView.scrollX, file.editorView.scrollY)
			}
		}
		// Native layout can replace text paint even when the buffer is unchanged.
		value.Value, value.Spans = file.snapshot(), m.paneSpans(p, file)
	}
}

func (m *workspaceModel) updateEditorGroups(world *module.Content, state *input.State) bool {
	g := m.editorGroups()
	if g == nil || g.main.style == "" {
		return false
	}
	point := state.Pointer()
	if m.editorDragBlocked() || m.screen != pencodeWorkspace || m.settingsOpen || m.quickOpen || m.closing.action != pencodeCloseNone {
		g.resize = nil
		return false
	}
	z := max(.01, float32(m.settings.Zoom)/100)
	if point.Pressed {
		x, y := point.PressX/z, point.PressY/z
		area := m.dockBounds(world, dockNone)
		for i := -1; i < len(g.panes); i++ {
			p := &g.main
			if i >= 0 {
				p = g.panes[i]
				if !p.seen {
					continue
				}
			}
			r := p.box.bounds(area)
			if i >= 0 && m.pointerInsideRefs(world, x, y, []string{p.rail}) {
				g.resize, g.initial, g.origin, g.extent = p, float32(p.Share), x, r.Width
				if p.Edge.vertical() {
					g.origin, g.extent = y, r.Height
				}
				break
			}
			if !languageRectContains(r, x, y) {
				continue
			}
			if y >= r.Y+36 && p.tab.surface == nil && !m.isCurrentTab(p.tab) {
				m.editor.saveView(world, m)
				m.selectEditorTab(p.tab)
				m.editor.restoreFocus = m.textEditorActive()
				return true
			}
			break
		}
	}
	if p := g.resize; p != nil {
		if m.uiKey(state, input.KeyEscape) || !point.Down && !point.Released {
			p.Share, g.resize = uint16(g.initial), nil
			return true
		}
		pos := point.X / z
		if p.Edge.vertical() {
			pos = point.Y / z
		}
		delta := pos - g.origin
		if p.Edge.after() {
			delta = -delta
		}
		size := uint16(max(1200, min(8800, g.initial*(1+delta/max(1, g.extent)))))
		changed := size != p.Share
		p.Share = size
		if point.Released {
			g.resize = nil
			m.commitLayout()
		}
		return changed
	}
	return false
}

// Test the current main pane before removing the dragged pane from the grid.
// The center merges tabs, while the perimeter remains available for docking.
func (m *workspaceModel) dropEditorTab(world *module.Content, tab pencodeEditorTab, x, y float32, join, release bool) bool {
	if m.drawer.narrow {
		return false
	}
	area := m.dockBounds(world, dockNone)
	if !languageRectContains(area, x, y) {
		changed := m.dock.preview != ""
		m.dock.preview = ""
		return changed
	}
	g := m.editorGroups()
	id := tab.paneID()
	remove := -1
	share := uint16(5000)
	if g != nil {
		// When dragging the last tab out of the strip the innermost pane
		// takes its place, so preview the cut against its parent rectangle.
		last, remaining := -1, len(m.tabLayout)
		for i, p := range g.panes {
			if p.editorPaneID == id {
				remove, share = i, p.Share
			} else if p.seen {
				last = i
				remaining--
			}
		}
		if remove >= 0 && !join {
			r := g.main.box.bounds(area)
			if languageRectContains(r, x, y) && y >= area.Y+8 {
				margin := min(36, min(r.Width, r.Height)*.2)
				join = y < r.Y+36 || dockSide(r, x, y, margin) == dockCenter
			}
		}
		if remove < 0 && remaining == 1 {
			remove = last
		}
	}
	var skip *editorPane
	if remove >= 0 {
		skip = g.panes[remove]
	}
	layout := m.currentDock(world, area)
	target, edge := dockNone, dockSide(area, x, y, 20)
	space := workspaceBox()
	if join || edge == dockCenter {
		target = dockEditor
		if !join {
			for p := dockTree; p <= dockTools; p++ {
				if languageRectContains(m.dockBounds(world, p), x, y) {
					target = p
					break
				}
			}
		}
		grid := m.paneGrid(layout, m.bottom.active != pencodePanelClosed, skip, false)
		space = grid.cell[target]
		r := space.bounds(area)
		edge = dockSide(r, x, y, max(r.Width, r.Height))
	}
	if !join {
		space, _ = space.split(edge, int(share))
	}
	box := space.bounds(area)
	if !release {
		style := languageUnderlineStyle(m.dock.preview, box.X-1, box.Y-1, box.Width, box.Height)
		changed := style != m.dock.preview
		m.dock.preview = style
		return changed
	}
	store := m.storedView(m.activeProjectState())
	if g == nil {
		g = &editorGroups{}
		store.editors = g
	}
	if remove >= 0 {
		g.remove(remove)
	}
	if join {
		if len(g.panes) == 0 {
			store.editors = nil
		}
		g.main.editorPaneID = id
		m.selectEditorTab(tab)
	} else {
		if tab.project != nil && tab.path != "" {
			pinProjectFile(tab.project, tab.path)
		}
		if tab.source != nil {
			tab.source.Preview = false
		}
		m.dock.layout = layout
		p := g.add(editorPaneState{editorPaneID: id, Share: share, Edge: edge, Target: target})
		p.tab = tab
		if g.main.editorPaneID == (editorPaneID{}) || g.main.editorPaneID == id {
			var next pencodeEditorTab
			for _, slot := range m.tabLayout {
				if g.byID[slot.tab.paneID()] != nil {
					continue
				}
				if m.isCurrentTab(slot.tab) {
					next = slot.tab
					break
				}
				if next == (pencodeEditorTab{}) {
					next = slot.tab
				}
			}
			g.main.editorPaneID = next.paneID()
			if tab.surface != nil && m.isCurrentTab(tab) {
				m.selectEditorTab(next)
			}
		}
	}
	m.commitLayout()
	return true
}

// Serialize cache misses for visible panes without replacing the active
// editor's incremental parse or interrupting a comparison.
func (m *workspaceModel) paneSpans(p *editorPane, file *openFile) []scene.TextSpan2D {
	m.ensureSyntaxTheme()
	if entry, ok := m.highlightCache.get(file, m.syntaxTheme, m.syntaxDefinitions); ok {
		p.paint = nil
		return entry.spans
	}
	if paint := p.paint; paint != nil && paint.file == file && paint.source == file.snapshot() &&
		paint.theme == m.syntaxTheme && paint.definitions == m.syntaxDefinitions {
		return paint.spans
	}
	p.paint = nil
	h := &m.paneHighlight
	if h.pending == nil && m.backendConnected() {
		if h.worker == nil {
			h.worker, h.cancel = m.newHighlightWorker()
		}
		job := fileHighlightJob(file)
		job.theme, job.definitions, job.snapshot = m.syntaxTheme, m.syntaxDefinitions, true
		job.lineInfoFormat = m.tr("行 %d · %d 字符")
		h.pending = p
		h.worker.submit(job)
	}
	return nil
}

func (m *workspaceModel) pollPaneHighlight(g *editorGroups) {
	h := &m.paneHighlight
	p := h.pending
	if p == nil {
		return
	}
	h.worker.poll(func(result *pencodeHighlightResult) {
		h.pending = nil
		job := result.job
		if g == nil || p != &g.main && g.byID[p.editorPaneID] != p || m.isCurrentTab(p.tab) ||
			p.tab.path != job.path || p.tab.file(m) != job.file || job.file.snapshot() != job.documentText ||
			job.theme != m.syntaxTheme || job.definitions != m.syntaxDefinitions {
			return
		}
		m.cacheFileHighlight(result, p)
	})
}
