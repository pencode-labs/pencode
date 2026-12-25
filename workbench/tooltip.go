package workbench

import (
	"strings"
	"time"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

const pencodeTooltipDelay = 450 * time.Millisecond

type pencodeTooltip struct {
	due        time.Time
	id, text   string
	control    ecs.Entity
	x, y       float32
	open       bool
	dismissed  bool
	positioned bool
}

// Read current metadata directly: title updates need not repaint the control.
func tooltipText(node htmlui.Node) string {
	classes, _ := node.Attribute("class")
	for class := range strings.FieldsSeq(classes) {
		if class == "pencode-window-control" {
			return ""
		}
	}
	if title, _ := node.Attribute("title"); strings.TrimSpace(title) != "" {
		return strings.TrimSpace(title)
	}
	label, _ := node.Attribute("aria-label")
	return strings.TrimSpace(label)
}

func (model *workspaceModel) renderTooltip(view *htmlui.View) {
	t := &model.tooltip
	view.Text("tooltip", t.text)
	setPanelVisible(view, "tooltip", t.open)
}

func (model *workspaceModel) syncTooltip(world *module.Content, now time.Time) {
	state, ok := world.Resource[*input.State]()
	if !ok || state == nil {
		return
	}
	t := &model.tooltip
	previous := t.open
	p := state.Pointer()
	var control ecs.Entity
	var button htmlui.Control
	var bounds htmlui.Rect
	var label string
	zoom := max(float32(model.settings.Zoom)/100, .01)
	if p.Device == input.PointerDeviceMouse && !model.sourceState().MenuOpen {
		for entity, pair := range world.Query2[htmlui.Control, scene.InputState2D]() {
			c, pointer := pair.A.Get(), pair.B.Get()
			if c.Owner == model.surface && c.Tag == "button" && c.ID != "" && pointer.Hovered {
				control, button = entity, c
				break
			}
		}
		if control != 0 {
			if node, found := world.HTMLNode(model.surface, button.ID); found {
				label = tooltipText(node)
			}
		} else if model.folderSearch.open && model.folderSearch.detail != "" {
			node, ok := world.HTMLNode(model.surface, "folder-search-status")
			if ok {
				bounds, _ = node.Bounds()
				if languageRectContains(bounds, p.X/zoom, p.Y/zoom) {
					control, label = model.surface, model.folderSearch.detail
				}
			}
		} else if model.editor.git != nil {
			control, label, bounds = model.gitAnnotationTooltip(world, p.X/zoom, p.Y/zoom)
		}
	}
	if control == 0 {
		*t = pencodeTooltip{}
	} else if control != t.control || label != t.text {
		*t = pencodeTooltip{control: control, id: button.ID, text: label, due: now.Add(pencodeTooltipDelay)}
	}
	if p.Down || p.Pressed || p.Released || p.WheelX != 0 || p.WheelY != 0 || model.uiKey(state, input.KeyEscape) {
		t.open, t.dismissed = false, true
	}
	if t.control != 0 && t.text != "" && !t.open && !t.dismissed {
		if now.Before(t.due) {
			if model.app != nil && model.app.WakeAt != nil {
				model.app.WakeAt(t.due)
			}
		} else {
			t.open = true
		}
	}
	popup, found := world.HTMLNode(model.surface, "pencode-tooltip")
	if !found {
		return
	}
	if previous != t.open {
		popup.SetText(t.text)
		popup.SetHidden(!t.open)
	}
	if !t.open {
		return
	}
	if bounds.Height == 0 {
		position := world.Ref[scene.UIGlobalTransform](t.control)
		buttonSize := world.Ref[scene.Size2D](t.control)
		if position == nil || buttonSize == nil {
			return
		}
		bounds = htmlui.Rect{X: position.Matrix[12] / zoom, Y: position.Matrix[13] / zoom, Height: buttonSize.Height * position.Matrix[5] / zoom}
	}
	root, _ := world.HTMLNode(model.surface, "pencode-root")
	viewport, _ := root.Bounds()
	size, measured := popup.Bounds()
	if !measured {
		return
	}
	x := max(8, min(bounds.X, viewport.Width-size.Width-8))
	y := bounds.Y + bounds.Height + 6
	if y+size.Height > viewport.Height-8 {
		y = bounds.Y - size.Height - 6
	}
	y = max(8, y)
	if !t.positioned || t.x != x || t.y != y {
		t.x, t.y, t.positioned = x, y, true
		world.HTMLSetOffset(model.surface, "pencode-tooltip", x, y)
	}
}
