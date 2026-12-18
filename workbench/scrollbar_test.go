package workbench

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

func TestVerticalScrollbarsStayAtRightEdge(t *testing.T) {
	app, model, _, state := languageInteractionFixture(t)
	project := model.activeProjectState()
	project.Entries = make([]treeEntry, 100)
	for i := range project.Entries {
		project.Entries[i] = treeEntry{Path: fmt.Sprintf("file-%03d.go", i), Openable: true}
	}
	project.tree.revision++
	markPencodeRootDirtyByModel(model.fontResources, model)
	languageInteractionStep(t, app)
	world := app.World
	var tree, editor ecs.Entity
	for entity, part := range world.Query[htmlui.ScrollbarPart]().All {
		if p := part.Ref(); p.Area == project.tree.area && p.Axis == htmlui.ScrollbarVertical && p.Kind == htmlui.ScrollbarThumb {
			tree = entity
		}
	}
	for entity, visual := range world.Query[htmlui.ControlVisual]().All {
		if v := visual.Ref(); v.Control == model.editor.control && v.Kind == htmlui.ControlVisualScrollThumbVertical {
			editor = entity
		}
	}
	check := func(thumb, owner ecs.Entity, edge float32, draggable bool) {
		t.Helper()
		if thumb == 0 {
			t.Fatal("missing vertical thumb")
		}
		parent := world.GetRef[scene.UIGlobalTransform](owner).Matrix
		right := parent[12] + edge*parent[0]
		assertWidth := func(want float32) {
			t.Helper()
			size := world.GetRef[scene.Size2D](thumb)
			matrix := world.GetRef[scene.UIGlobalTransform](thumb).Matrix
			width := size.Width * matrix[0]
			if math.Abs(float64(width-want*parent[0])) > .01 || math.Abs(float64(matrix[12]+width-right)) > .01 {
				t.Fatalf("thumb width %g, right %g, want width %g, right %g", width, matrix[12]+width, want*parent[0], right)
			}
		}
		assertWidth(4)
		matrix := world.GetRef[scene.UIGlobalTransform](thumb).Matrix
		x, y := float64(right-2), float64(matrix[13]+10)
		send := func(kind input.EventKind) {
			state.Enqueue(input.Event{Kind: kind, Button: input.MouseLeft, X: x, Y: y})
			languageInteractionStep(t, app)
		}
		send(input.EventMouseMove)
		assertWidth(8)
		if !draggable {
			x -= 40
			send(input.EventMouseMove)
			assertWidth(4)
			return
		}
		send(input.EventMouseDown)
		x, y = x-40, y+40
		send(input.EventMouseMove)
		assertWidth(8)
		if world.GetRef[scene.UIGlobalTransform](thumb).Matrix[13] <= matrix[13] {
			t.Fatal("drag did not move thumb down")
		}
		send(input.EventMouseUp)
		assertWidth(4)
	}
	check(tree, project.tree.area, world.GetRef[scene.UIScroll](project.tree.area).ViewportSize.X(), true)
	box := world.GetRef[htmlui.Control](model.editor.control).PaddingBox
	check(editor, model.editor.control, box.X+box.Width, true)
	if err := model.applyExtensionUI("test", &extensions.ActionSession{}, peb.UI{ID: "menu", Kind: peb.EditorTab, View: &peb.EditorView{
		HTML: `<select data-ref="list">` + strings.Repeat("<option>Item</option>", 100) + `</select>`,
	}}); err != nil {
		t.Fatal(err)
	}
	markPencodeRootDirtyByModel(model.fontResources, model)
	languageInteractionStep(t, app)
	control, ok := model.fontResources.HTMLControl(model.surface, model.actions.ui.editor.prefix+"control-list")
	if !ok {
		t.Fatal("cannot open selector")
	}
	engineui.SetHTMLSelectOpen(world, control, true)
	languageInteractionStep(t, app)
	var list, thumb ecs.Entity
	for entity, item := range world.Query[engineui.SelectorList]().All {
		if item.Ref().Selector == control {
			list = entity
		}
	}
	for entity, row := range scrollbarParts[engineui.SelectorScrollThumbPart](world).All {
		if row.A.Ref().Owner == list {
			thumb = entity
		}
	}
	if list == 0 {
		t.Fatal("missing selector list")
	}
	check(thumb, list, world.GetRef[scene.Size2D](list).Width, false)
	if n := testing.AllocsPerRun(100, func() { syncVerticalScrollbars(world) }); n != 0 {
		t.Fatalf("idle scrollbar sync allocated %g times", n)
	}
}
