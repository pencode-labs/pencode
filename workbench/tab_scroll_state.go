package workbench

import (
	"strconv"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	uinode "github.com/onix-engine/onix/scene/node"
)

const customEditorViewportID = "custom-editor"

type pencodeTabScrollOffset struct {
	id       string
	position [2]float32
}

// CSS can make any content container scroll independently of its tab.
// Give containers a lookup ID when the extension did not supply one.
func tabScrollNodeID(node *uinode.Node, prefix, refPrefix string, index int) string {
	if node.Type != uinode.ElementNode {
		return ""
	}
	switch node.Data {
	case "button", "input", "select", "textarea":
		return ""
	}
	if _, region := node.Attr("data-pencode-region"); !region && len(node.Children) == 0 && node.AttrValue("data-pencode-grid") == "" {
		return ""
	}
	id := node.AttrValue("id")
	if id == "" {
		if ref := node.AttrValue("data-ref"); ref != "" {
			id = refPrefix + ref
		} else {
			id = prefix + strconv.Itoa(index)
		}
		node.SetAttr("id", id)
	}
	return id
}

func tabScrollArea(world *module.Content, surface ecs.Entity, id string) ecs.Entity {
	node, _ := world.HTMLNode(surface, id)
	area, _ := node.ScrollContainer()
	return area
}

func appendTabScrollOffsets(world *module.Content, surface ecs.Entity, offsets []pencodeTabScrollOffset, ids []string) []pencodeTabScrollOffset {
	for _, id := range ids {
		if area := tabScrollArea(world, surface, id); area != 0 {
			if scroll := world.Ref[scene.UIScroll](area); scroll != nil && scroll.Position != [2]float32{} {
				offsets = append(offsets, pencodeTabScrollOffset{id: id, position: scroll.Position})
			}
		}
	}
	return offsets
}

func restoreTabScroll(scroll *scene.UIScroll, position [2]float32, end bool) bool {
	if scroll == nil {
		return false
	}
	previous := scroll.Position
	for axis := range 2 {
		scroll.Position[axis] = min(0, max(scroll.ViewportSize[axis]-scroll.ContentSize[axis], position[axis]))
		scroll.Momentum[axis] = 0
	}
	if end {
		scroll.Position[1] = min(0, scroll.ViewportSize.Y()-scroll.ContentSize.Y())
	}
	return scroll.Position != previous
}

func restoreTabScrollOffsets(world *module.Content, surface ecs.Entity, offsets []pencodeTabScrollOffset) (changed bool) {
	for _, offset := range offsets {
		changed = restoreTabScroll(world.Mut[scene.UIScroll](tabScrollArea(world, surface, offset.id)), offset.position, false) || changed
	}
	return changed
}

// The old document's native scroll areas still exist while the root renders.
func (m *workspaceModel) setRenderedCustomDocument(next *pencodeCustomDocument) {
	previous := m.renderedCustomDoc
	if previous == next {
		return
	}
	if world := m.fontResources; previous != nil && world != nil && !previous.restoreScroll {
		clear(previous.scrolls)
		previous.scrolls = appendTabScrollOffsets(world, m.surface, previous.scrolls[:0], previous.scrollIDs)
		if scroll := world.Ref[scene.UIScroll](tabScrollArea(world, m.surface, customEditorViewportID)); scroll != nil {
			previous.outerScroll = scroll.Position
		}
	}
	m.renderedCustomDoc = next
	if next != nil {
		next.restoreScroll = true
	}
}

func (m *workspaceModel) restoreCustomTabScroll(world *module.Content) bool {
	doc := m.renderedCustomDoc
	if doc == nil || !doc.restoreScroll || doc.definition == nil {
		return false
	}
	doc.restoreScroll = false
	scroll := world.Mut[scene.UIScroll](tabScrollArea(world, m.surface, customEditorViewportID))
	changed := restoreTabScroll(scroll, doc.outerScroll, false)
	return restoreTabScrollOffsets(world, m.surface, doc.scrolls) || changed
}
