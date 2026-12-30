package workbench

import (
	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

type gitAnnotationPaint struct {
	theme              *pencodeTheme
	status             gitAnnotation
	backgrounds        []ecs.Entity
	buffer             []byte
	serial             uint64
	lane, rows, labels ecs.Entity
	stack              scene.UIStackIndex
	width              float32
	matched            bool
}

func (p *gitAnnotationPaint) sync(world *module.Content, m *workspaceModel, text *scene.Text2D, stack scene.UIStackIndex, x, width, height, y, firstY float32, layoutChanged bool) {
	editor := &m.editor
	a := editor.git
	if !world.IsAlive(p.lane) {
		bundle := ecs.NewBundle(10)
		bundle.Put(scene.UITransformFromXY(x, 0))
		bundle.Put(scene.UIGlobalTransform{})
		bundle.Put(scene.Parent{Entity: editor.gutter})
		bundle.Put(scene.AnchorTopLeft)
		bundle.Put(scene.Visibility{Visible: true})
		bundle.Put(scene.InputTarget2D{Width: width, Height: height})
		bundle.Put(stack)
		p.lane = world.Spawn(bundle)

		bundle = ecs.NewBundle(3)
		bundle.Put(scene.UITransformFromXY(0, y))
		bundle.Put(scene.UIGlobalTransform{})
		bundle.Put(scene.Parent{Entity: p.lane})
		p.rows = world.Spawn(bundle)

		bundle = ecs.NewBundle(7)
		bundle.Put(scene.UITransformFromXY(gitAnnotationPadding, 0))
		bundle.Put(scene.UIGlobalTransform{})
		bundle.Put(scene.Parent{Entity: p.rows})
		bundle.Put(scene.AnchorTopLeft)
		bundle.Put(scene.Visibility{Visible: true})
		bundle.Put(scene.NewText2D(""))
		bundle.Put(stack + 1)
		p.labels = world.Spawn(bundle)
		layoutChanged = true
	}
	world.SetIfChanged(p.lane, scene.Visibility{Visible: true})
	world.SetIfChanged(p.lane, scene.InputTarget2D{Width: width, Height: height})
	world.SetIfChanged(p.lane, stack)
	world.SetIfChanged(p.lane, scene.UITransformFromXY(x, 0))
	world.SetIfChanged(p.labels, scene.Visibility{Visible: true})
	world.SetIfChanged(p.rows, scene.UITransformFromXY(0, y))
	matched := a.query.source == text.Value
	if !layoutChanged && p.serial == a.result.serial && p.status == a.status && p.matched == matched && p.theme == m.workbenchTheme && p.stack == stack && p.width == width {
		return
	}
	p.serial, p.status, p.matched, p.theme, p.stack, p.width = a.result.serial, a.status, matched, m.workbenchTheme, stack, width
	world.SetIfChanged(p.labels, stack+1)

	labels := world.Mut[scene.Text2D](p.labels)
	labels.Font, labels.FontSize, labels.DPI = text.Font, text.FontSize, text.DPI
	labels.LineHeight, labels.InkOffsetY = text.LineHeight, text.InkOffsetY
	labels.MaxWidth = width - 2*gitAnnotationPadding
	labels.Color = pencodeSyntaxColor(m.syntaxTheme.EditorForeground())
	used := 0
	buffer := p.buffer[:0]
	if a.status.label != "" {
		buffer = append(buffer, a.status.label...)
	} else if matched && p.theme != nil {
		previousY := firstY
		for i, number := range editor.sourceLines {
			item, id := a.annotation(number)
			if id == 0 {
				continue
			}
			_, _, row, _ := scene.TextLineRange2D(text, editor.firstLine+i)
			for range int((row.Y-previousY)/text.LineHeight + .5) {
				buffer = append(buffer, '\n')
			}
			previousY = row.Y
			buffer = append(buffer, item.label...)
			entity := editorSpriteEntity(world, &p.backgrounds, &used, p.rows, stack)
			world.SetIfChanged(entity, scene.UITransformFromXY(0, row.Y-firstY))
			sprite := scene.NewSprite2D()
			sprite.Width, sprite.Height = width, text.LineHeight
			sprite.Shape = scene.RoundedRectShape2D(p.theme.gitAnnotation[item.color], 0)
			world.SetIfChanged(entity, scene.Size2D{Width: sprite.Width, Height: sprite.Height})
			world.SetIfChanged(entity, sprite)
		}
	}
	p.buffer = buffer
	if string(buffer) != labels.Value.String() {
		labels.SetValue(string(buffer))
	}
	for _, entity := range p.backgrounds[used:] {
		world.SetIfChanged(entity, scene.Visibility{})
	}
}

// Input routes belong to the host. Only forward wheel events so clicking the
// annotation lane cannot move the caret or start a text selection.
func (editor *pencodeEditor) bindGitAnnotationWheel(world *ecs.World) error {
	if editor.git == nil {
		return nil
	}
	lane := editor.git.paint.lane
	if lane == 0 || world.Has[scene.InputRoute2D](lane) {
		return nil
	}
	return world.Insert(lane, scene.InputRoute2D{Handle: editor.routeGitAnnotationWheel})
}

func (editor *pencodeEditor) routeGitAnnotationWheel(world *ecs.World, ctx *scene.InputEventContext) {
	if ctx.Event.Kind == scene.InputEventWheel && world.IsAlive(editor.control) {
		event := *ctx.Event
		event.Entity, event.Path = editor.control, nil
		scene.DispatchInputEvent(world, event)
		ctx.Consume()
	}
}

func (p *gitAnnotationPaint) dispose(world *module.Content) {
	for _, entity := range p.backgrounds {
		world.Despawn(entity)
	}
	world.Despawn(p.labels)
	world.Despawn(p.rows)
	world.Despawn(p.lane)
}

func (p *gitAnnotationPaint) hide(world *module.Content) {
	if p.width == 0 {
		return
	}
	p.width = 0
	world.SetIfChanged(p.lane, scene.Visibility{})
	world.SetIfChanged(p.labels, scene.Visibility{})
	for _, entity := range p.backgrounds {
		world.SetIfChanged(entity, scene.Visibility{})
	}
}

func (m *workspaceModel) gitAnnotationTooltip(world *module.Content, x, y float32) (ecs.Entity, string, htmlui.Rect) {
	width := m.gitAnnotationWidth()
	a := m.editor.git
	if width == 0 || a == nil || a.query.file != m.activeFile() || m.settingsOpen || m.quickOpen || m.languageUI.contextOpen || m.fileContext.open || m.closing.action != pencodeCloseNone {
		return 0, "", htmlui.Rect{}
	}
	node, ok := world.HTMLNode(m.surface, "editor-gutter")
	if !ok {
		return 0, "", htmlui.Rect{}
	}
	bounds, ok := node.Bounds()
	bounds.X += bounds.Width - float32(width)
	bounds.Width = float32(width)
	if !ok || !languageRectContains(bounds, x, y) {
		return 0, "", htmlui.Rect{}
	}
	ed := &m.editor
	text := world.Ref[scene.Text2D](ed.text)
	if text == nil || text.Value != a.query.source || text.LineHeight <= 0 {
		return 0, "", htmlui.Rect{}
	}
	transform, _ := world.Get[scene.UITransform](ed.text)
	origin := bounds.Y + transform.Translation.Y.Value
	visual := editorLineAtY(text, y-origin)
	if offset := visual - ed.firstLine; visual >= 0 && offset >= 0 && offset < len(ed.sourceLines) {
		annotation, id := a.annotation(ed.sourceLines[offset])
		if id == 0 && visual == ed.firstLine {
			annotation = a.status
		}
		if annotation.detail != "" {
			_, _, row, _ := scene.TextLineRange2D(text, visual)
			return a.paint.lane, annotation.detail, htmlui.Rect{X: bounds.X, Y: origin + row.Y, Height: text.LineHeight}
		}
	}
	return 0, "", htmlui.Rect{}
}
