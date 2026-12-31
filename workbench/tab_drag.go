package workbench

import (
	"time"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

type pencodeTabDrag[T comparable] struct {
	nextScroll            time.Time
	source                T
	from, to              int
	grabX, grabY          float32
	previewX, previewY    float32
	active, suppressClick bool
	positioned, detached  bool
}

func (drag *pencodeTabDrag[T]) previewIndex(slot int) int {
	switch {
	case slot == drag.to:
		return drag.from
	case drag.from <= slot && slot < drag.to:
		return slot + 1
	case drag.to < slot && slot <= drag.from:
		return slot - 1
	}
	return slot
}

func (drag *pencodeTabDrag[T]) syncPreview(m *workspaceModel, world *module.Content, pointer input.Pointer, id string) {
	if !drag.active {
		return
	}
	preview, _ := world.HTMLNode(m.surface, id)
	bounds, ok := preview.Bounds()
	if !ok {
		return
	}
	zoom := max(float32(m.settings.Zoom)/100, .01)
	x := min(max(0, pointer.X/zoom-drag.grabX-bounds.X), max(0, m.viewportWidth/zoom-bounds.Width-bounds.X))
	y := min(max(0, pointer.Y/zoom-drag.grabY-bounds.Y), max(0, m.viewportHeight/zoom-bounds.Height-bounds.Y))
	if !drag.positioned || x != drag.previewX || y != drag.previewY {
		drag.positioned = world.HTMLSetOffset(m.surface, id, x, y)
		drag.previewX, drag.previewY = x, y
	}
}

// tabDragSystem resolves drags before pointer releases can activate a tab.
func (s *Session) tabDragSystem() ecs.SystemConfig {
	return ecs.SystemConfig{
		Name: "update_pencode_tab_drag", Before: []string{"dispatch_pointer_events_2d"},
		System: func(c *ecs.SystemContext) error {
			if s.active != nil {
				m := s.active.model
				if state, ok := c.World.GetResource[*input.State](); ok {
					groupChanged := m.updateEditorGroups(m.fontResources, state)
					dockChanged := m.updateDockDrag(m.fontResources, state)
					projectChanged := m.updateProjectTabDrag(m.fontResources, state)
					if m.updateEditorTabDrag(m.fontResources, state) || projectChanged || groupChanged || dockChanged && !m.dock.drag.active {
						markPencodeRootDirtyByModel(m.fontResources, m)
					} else if dockChanged {
						m.refreshRegion(m.fontResources, pencodeRefreshLayout)
					}
				}
			}
			return nil
		},
	}
}

func (drag *pencodeTabDrag[T]) update(m *workspaceModel, world *module.Content, state *input.State, strip string, count int, tabAt func(int) (T, string, string, bool), move func(int, int), split func(T, float32, float32, bool, bool) bool) bool {
	var zero T
	pointer := state.Pointer()
	if drag.suppressClick && (pointer.Pressed || m.uiKey(state, input.KeyEnter) || m.uiKey(state, input.KeySpace)) {
		drag.suppressClick = false
	}
	if drag.source == zero && !pointer.Pressed {
		return false
	}
	if m.screen != pencodeWorkspace || count < 2 || m.settingsOpen || m.quickOpen || m.folderSearch.open ||
		m.fileContext.dialog != "" || m.closing.action != pencodeCloseNone || m.market != nil && m.market.open ||
		m.uiKey(state, input.KeyEscape) || state.MousePressed(input.MouseRight) ||
		pointer.Device != input.PointerDeviceMouse || !pointer.Down && !pointer.Released {
		return drag.finish()
	}
	node, _ := world.HTMLNode(m.surface, strip)
	viewport, ok := node.Bounds()
	if !ok {
		return drag.finish()
	}
	zoom := max(float32(m.settings.Zoom)/100, .01)
	x, y := pointer.X/zoom, pointer.Y/zoom
	px, py := pointer.PressX/zoom, pointer.PressY/zoom
	changed := false
	if pointer.Pressed {
		changed = drag.finish()
		// The press location still identifies the tab when press and move arrive together.
		if !languageRectContains(viewport, px, py) && (split == nil || m.editorGroups() == nil) {
			return changed
		}
	}
	area, _ := node.ScrollContainer()
	scroll := world.Ref[scene.UIScroll](area)
	var offset float32
	if scroll != nil {
		offset = scroll.Position.X()
	}
	if pointer.Pressed {
		for i := range count {
			source, id, selectID, detached := tabAt(i)
			tx := px
			if !detached {
				if !languageRectContains(viewport, px, py) {
					continue
				}
				tx -= offset
			}
			selectNode, _ := world.HTMLNode(m.surface, selectID)
			bounds, ok := selectNode.Bounds()
			if ok && languageRectContains(bounds, tx, py) {
				tab, _ := world.HTMLNode(m.surface, id)
				if box, ok := tab.Bounds(); ok {
					drag.source, drag.detached = source, detached
					drag.grabX, drag.grabY = tx-box.X, py-box.Y
				}
				break
			}
		}
	}
	if drag.source == zero {
		return changed
	}
	dx, dy := x-px, y-py
	if !drag.active && dx*dx+dy*dy < 36 {
		if pointer.Released {
			drag.finish()
		}
		return changed
	}
	changed = changed || !drag.active
	drag.active, drag.suppressClick = true, true
	m.lastFileClick = 0
	from, to := -1, 0
	// Only project tabs allow vertical drift. Below the editor strip
	// the pointer already targets the top edge of the document.
	dropArea := viewport
	if split == nil {
		dropArea.Y -= viewport.Height
		dropArea.Height += 2 * viewport.Height
	}
	inside := languageRectContains(dropArea, x, y)
	// Keep the workspace top edge reachable even when the tab strip spans it.
	if inside && split != nil && !m.drawer.narrow && y < viewport.Y+8 && y < m.dockBounds(world, dockNone).Y+8 {
		inside = false
	}
	if inside && !drag.detached && !pointer.Released && scroll != nil && scroll.Horizontal && !scroll.DisableInput {
		offset = drag.scroll(m, world, area, scroll, viewport, x)
	} else {
		drag.nextScroll = time.Time{}
	}
	// Only the other tabs have insertion midpoints. The moving gap itself
	// must stay put while the pointer rests inside it.
	for index := range count {
		source, id, _, detached := tabAt(index)
		if source == drag.source {
			from = index
			if !inside || drag.detached {
				to = from
				break
			}
		} else if inside && !detached {
			tab, _ := world.HTMLNode(m.surface, id)
			if bounds, ok := tab.Bounds(); ok && x-offset >= bounds.X+bounds.Width/2 {
				to = index + 1
				if from >= 0 {
					to--
				}
			}
		}
	}
	if from < 0 {
		return drag.finish()
	}
	if split != nil && (!inside || drag.detached) {
		changed = split(drag.source, x, y, inside, pointer.Released) || changed
		to = from
	}
	if pointer.Released {
		if from != to {
			move(from, to)
			m.commitLayout()
		}
		return drag.finish()
	}
	changed = changed || drag.from != from || drag.to != to
	drag.from, drag.to = from, to
	return changed
}

func (drag *pencodeTabDrag[T]) finish() bool {
	active := drag.active
	*drag = pencodeTabDrag[T]{suppressClick: drag.suppressClick}
	return active
}

func (drag *pencodeTabDrag[T]) scroll(m *workspaceModel, world *module.Content, area ecs.Entity, scroll *scene.UIScroll, viewport htmlui.Rect, x float32) float32 {
	offset := scroll.Position.X()
	edge := min(20, viewport.Width/4)
	leftLimit := min(0, scroll.ViewportSize.X()-scroll.ContentSize.X())
	next := offset
	switch {
	case x < viewport.X+edge:
		next = min(0, offset+12)
	case x >= viewport.X+viewport.Width-edge:
		next = max(leftLimit, offset-12)
	}
	if next == offset {
		drag.nextScroll = time.Time{}
		return offset
	}
	now := time.Now()
	if !now.Before(drag.nextScroll) {
		scroll := world.Mut[scene.UIScroll](area)
		scroll.Position[0], scroll.Momentum[0] = next, 0
		offset = next
		drag.nextScroll = now.Add(32 * time.Millisecond)
		if m.app != nil {
			m.app.RequestRender()
		}
	}
	if m.app != nil && m.app.WakeAt != nil {
		m.app.WakeAt(drag.nextScroll)
	}
	return offset
}

func moveTab[T any](tabs []T, from, to int) {
	tab := tabs[from]
	if from < to {
		copy(tabs[from:to], tabs[from+1:to+1])
	} else {
		copy(tabs[to+1:from+1], tabs[to:from])
	}
	tabs[to] = tab
}

// Keep hit testing in committed order even while the placeholder moves.
type editorTabSlot struct {
	pane         *editorPane
	tab          pencodeEditorTab
	id, selectID string
}

func (slot *editorTabSlot) bind(tab pencodeEditorTab, props *tabProps) {
	if slot.tab != tab {
		slot.tab = tab
		if tab.source != nil {
			slot.id = "sc-tab-group:" + tab.source.Key
			slot.selectID = "sc-tab:" + tab.source.Key
		} else {
			slot.id = fileTabID(tab.project, props.Path)
			slot.selectID = "select-" + slot.id
		}
	}
	if tab.source == nil {
		if props.Active {
			slot.id = "active-tab"
		} else if slot.id == "active-tab" {
			slot.id = fileTabID(tab.project, props.Path)
		}
	}
	props.TabID, props.SelectID = slot.id, slot.selectID
}

func (m *workspaceModel) editorDragBlocked() bool {
	return m.drawer.open || m.projectMenu.open || m.actions.ui.overlay != nil || m.tabContext.open ||
		m.inputContext.open || m.fileContext.open || m.languageUI.contextOpen || m.terminalView.context.open ||
		m.session != nil && m.session.connection != nil && m.session.connection.open || m.sourceState().modal()
}

func (m *workspaceModel) updateEditorTabDrag(world *module.Content, state *input.State) bool {
	count := len(m.tabLayout)
	if m.editorDragBlocked() {
		count = 0
	}
	was := m.editorTabDrag.active
	preview := false
	changed := m.editorTabDrag.update(m, world, state, "tabs", count, func(i int) (pencodeEditorTab, string, string, bool) {
		slot := &m.tabLayout[i]
		if slot.pane != nil && state.PointerPressed() {
			point := state.Pointer()
			z := max(.01, float32(m.settings.Zoom)/100)
			grip := slot.pane.grip
			if m.pointerInsideRefs(world, point.PressX/z, point.PressY/z, []string{grip}) {
				return slot.tab, grip, grip, true
			}
		}
		return slot.tab, slot.id, slot.selectID, slot.pane != nil
	}, m.moveEditorTab, func(tab pencodeEditorTab, x, y float32, inside, release bool) bool {
		preview = !release
		return m.dropEditorTab(world, tab, x, y, inside, release)
	})
	if !preview && (was || m.editorTabDrag.active) && m.dock.preview != "" {
		m.dock.preview = ""
		changed = true
	}
	return changed
}
