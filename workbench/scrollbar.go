package workbench

import (
	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/mgl32"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func syncVerticalScrollbars(world *ecs.World) {
	for _, row := range world.Query3[htmlui.ScrollbarPart, scene.Size2D, scene.UITransform]().All {
		part := row.A.Ref()
		if part.Axis != htmlui.ScrollbarVertical || part.Kind != htmlui.ScrollbarThumb {
			continue
		}
		if scroll := world.GetRef[scene.UIScroll](part.Area); scroll != nil {
			width := row.B.Ref().Width
			alignVerticalThumb(row.C, width, scroll.ScrollbarSize, width == scroll.ScrollbarSize)
		}
	}
	for _, row := range scrollbarParts[engineui.ScrollThumbVerticalPart](world).All {
		if area := world.GetRef[engineui.Textarea](row.A.Ref().Owner); area != nil {
			width := row.B.Ref().Width
			alignVerticalThumb(row.C, width, area.BarSize, width == area.BarSize)
		}
	}
	for _, row := range scrollbarParts[engineui.SelectorScrollThumbPart](world).All {
		list := row.A.Ref().Owner
		scroll, ok := world.Get[scene.UIScroll](list)
		width := row.B.Ref().Width
		if !ok || scroll.DisableInput || width <= 0 {
			continue
		}
		// Select menus paint a fixed, centered thumb without reporting a
		// track width. Recover the track for hover testing on a local copy.
		size, _ := world.Get[scene.Size2D](list)
		scroll.ScrollbarSize = 2*(size.Width-row.C.Ref().Translation.X.Value) - width
		active := scroll.ActiveScrollbars(world, list, size)
		alignVerticalThumb(row.C, width, scroll.ScrollbarSize, active[htmlui.ScrollbarVertical])
	}
}

func scrollbarParts[P any](world *ecs.World) ecs.QueryView3[engineui.Relation[engineui.SurfaceStyle], scene.Size2D, scene.UITransform] {
	return world.Query3[engineui.Relation[engineui.SurfaceStyle], scene.Size2D, scene.UITransform](ecs.With[engineui.Part[P]]())
}

// Onix centers the native thumb, so its left edge is (track-native)/2.
// Leave the native layout and scroll range intact and scale toward the right edge.
func alignVerticalThumb(transform ecs.ComponentAccess[scene.UITransform], native, track float32, active bool) {
	if native <= 0 || track <= 0 {
		return
	}
	width := float32(4)
	if active {
		width = 8
	}
	width = min(width, track)
	matrix := mgl32.Scale3D(width/native, 1, 1)
	matrix[12] = (track+native)*.5 - width
	if transform.Ref().LinearMatrix != matrix {
		transform.Mut().LinearMatrix = matrix
	}
}
