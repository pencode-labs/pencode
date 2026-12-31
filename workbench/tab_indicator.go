package workbench

import (
	"math/bits"
	"strconv"
	"sync"
	"time"

	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

var tabBusyIndicator = [...]htmlui.VNode{{
	Key: 2, Tag: "span", Attributes: []htmlui.VNodeAttribute{{Name: "class", Value: "pencode-tab-busy-icon"}, {Name: "aria-hidden", Value: "true"}},
	Children: []htmlui.VNode{{Key: 0, Tag: "span"}, {Key: 1, Tag: "span"}, {Key: 2, Tag: "span"}, {Key: 3, Tag: "span"}, {Key: 4, Tag: "span"}, {Key: 5, Tag: "span"}, {Key: 6, Tag: "span"}, {Key: 7, Tag: "span"}},
}}

var tabUnreadIndicator = [...]htmlui.VNode{{Key: 1, Tag: "span", Attributes: []htmlui.VNodeAttribute{{Name: "class", Value: "pencode-tab-unread-icon"}, {Name: "aria-hidden", Value: "true"}}}}

// An infinite CSS animation keeps the entire window rendering. Background
// tabs instead move four retained dots once per step of the same 800 ms loop.
const tabBusyStep = 100 * time.Millisecond

type backgroundTabIndicator struct {
	id    string
	dots  [4]string
	nodes [1]htmlui.VNode
	once  sync.Once
}

var backgroundIndicators [maxExtensionSurfaces]backgroundTabIndicator

func backgroundTabIcon(slot uint8) *backgroundTabIndicator {
	icon := &backgroundIndicators[slot]
	icon.once.Do(func() {
		icon.id = "pencode-tab-busy-" + strconv.Itoa(int(slot))
		node := &icon.nodes[0]
		node.Key, node.Tag = 3, "span"
		node.Attributes = []htmlui.VNodeAttribute{{Name: "id", Value: icon.id}, {Name: "class", Value: "pencode-tab-busy-background"}, {Name: "aria-hidden", Value: "true"}}
		node.Children = make([]htmlui.VNode, len(icon.dots))
		for i := range icon.dots {
			icon.dots[i] = icon.id + "-" + strconv.Itoa(i)
			node.Children[i] = htmlui.VNode{Key: uint64(i), Tag: "span", Attributes: []htmlui.VNodeAttribute{{Name: "id", Value: icon.dots[i]}}}
		}
	})
	return icon
}

func (m *workspaceModel) syncBackgroundTabs(busy uint32, now time.Time) {
	state := &m.actions.ui
	tabs, _ := m.fontResources.HTMLNode(m.surface, "tabs")
	viewport, ok := tabs.Bounds()
	if !ok {
		busy = 0
	}
	if scroll := m.fontResources.Ref[scene.UIScroll](m.tabScroll.area); scroll != nil {
		viewport.X -= scroll.Position.X()
	}
	points := [...][2]float32{{4, 1}, {8, 1}, {8, 5}, {8, 9}, {8, 13}, {4, 13}, {4, 9}, {4, 5}}
	elapsed := time.Duration(now.UnixNano())
	phase := int(elapsed / tabBusyStep % time.Duration(len(points)))
	var visible uint32
	for ; busy != 0; busy &= busy - 1 {
		slot := bits.TrailingZeros32(busy)
		icon := backgroundTabIcon(uint8(slot))
		node, _ := m.fontResources.HTMLNode(m.surface, icon.id)
		rect, ok := node.Bounds()
		if !ok || rect.X+rect.Width <= viewport.X || rect.X >= viewport.X+viewport.Width {
			continue
		}
		visible |= 1 << slot
		if state.busyMask&(1<<slot) != 0 && now.Before(state.busyDeadline) {
			continue
		}
		for i, id := range icon.dots {
			p := points[(phase+len(points)-i)%len(points)]
			m.fontResources.HTMLSetOffset(m.surface, id, p[0], p[1])
		}
	}
	state.busyMask = visible
	if visible == 0 {
		state.busyDeadline = time.Time{}
		return
	}
	// WakeAt retains only the earliest pending wake. Re-register our step
	// even when another timer woke the window before the dots advanced.
	state.busyDeadline = now.Add(tabBusyStep - elapsed%tabBusyStep)
	if m.app != nil && m.app.WakeAt != nil {
		m.app.WakeAt(state.busyDeadline)
	}
}

// Reconcile the active indicator as a child. Toggling display on retained
// animated boxes forces the renderer to rebuild the whole surface.
func renderTabIndicator(view *htmlui.View, props *tabProps, foreground string) {
	// Only hidden surfaces receive background steps from syncExtensionUI.
	// A visible split pane can be unfocused.
	switch {
	case props.Busy && props.Surface != nil && !props.Surface.live():
		view.Keyed("close", backgroundTabIcon(props.Surface.busySlot).nodes[:])
	case props.Busy:
		view.Keyed("close", tabBusyIndicator[:])
	case props.Unread:
		view.Keyed("close", tabUnreadIndicator[:])
	default:
		nodes := [...]htmlui.VNode{{Key: 0, Tag: "img", Attributes: []htmlui.VNodeAttribute{{Name: "class", Value: "pencode-close-icon"}, {Name: "src", Value: props.Model.themedIcon("icons/close.svg", foreground)}, {Name: "alt", Value: ""}}}}
		view.Keyed("close", nodes[:])
	}
}
