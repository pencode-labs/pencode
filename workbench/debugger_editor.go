package workbench

import (
	"path"
	"slices"
	"strings"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/pencode-labs/pencode/debugger"
)

type pencodeDebugPaint struct {
	file      *openFile
	project   *pencodeProject
	filename  string
	dots      []ecs.Entity
	execution ecs.Entity
}

func (m *workspaceModel) updateDebugPointer(world *module.Content, state *input.State) bool {
	if !state.PointerPressed() || !m.textEditorActive() || m.settingsOpen || m.quickOpen || m.findOpen || m.closing.action != pencodeCloseNone || m.fileContext.open || m.fileContext.dialog != "" || m.market != nil && m.market.open {
		return false
	}
	zoom := max(float32(m.settings.Zoom)/100, .01)
	pointer := state.Pointer()
	x, y := pointer.PressX/zoom, pointer.PressY/zoom
	node, ok := world.HTMLNode(m.surface, "editor-gutter")
	if !ok {
		return false
	}
	bounds, ok := node.Bounds()
	if !ok || x < float32(bounds.X) || x >= float32(bounds.X)+18 || y < float32(bounds.Y) || y >= float32(bounds.Y+bounds.Height) {
		return false
	}
	text := world.Mut[scene.Text2D](m.editor.text)
	if text == nil || text.LineHeight <= 0 {
		return false
	}
	transform, _ := world.Get[scene.UITransform](m.editor.text)
	visual := editorLineAtY(text, y-float32(bounds.Y)-transform.Translation.Y.Value)
	if visual < 0 {
		return false
	}
	start, _, _, _ := scene.TextLineRange2D(text, visual)
	file := m.activeFile()
	buffer := file.snapshotBuffer()
	line := 0
	if buffer.MatchesSnapshot(text.Text()) {
		line, _ = buffer.Position(start)
	} else {
		line, _ = text.Text().Position(start)
	}
	line++
	if line <= 0 {
		return false
	}
	m.toggleDebugBreakpoint(world, line)
	return true
}

func (paint *pencodeDebugPaint) sync(world *module.Content, m *workspaceModel) {
	file, project := m.activeFile(), m.activeProjectState()
	visible := m.screen == pencodeWorkspace && m.textEditorActive() && !m.settingsOpen && file != nil && !file.page.Paged && project != nil
	used := 0
	defer func() {
		for _, entity := range paint.dots[used:] {
			world.SetIfChanged(entity, scene.Visibility{})
		}
	}()
	if paint.execution != 0 {
		world.SetIfChanged(paint.execution, scene.Visibility{})
	}
	if !visible || m.workbenchTheme == nil {
		paint.file, paint.project, paint.filename = nil, nil, ""
		return
	}
	if paint.file != file || paint.project != project {
		paint.file, paint.project = file, project
		paint.filename = editorFilePath(project.Path, file.Path)
	}
	text := world.Mut[scene.Text2D](m.editor.text)
	if text == nil || text.LineHeight <= 0 || text.Text() != file.snapshot() || !world.IsAlive(m.editor.gutter) {
		return
	}
	transform, _ := world.Get[scene.UITransform](m.editor.text)
	stack, _ := world.Get[scene.UIStackIndex](m.editor.text)
	bps := project.debugBreakpoints[file.Path]
	color := m.workbenchTheme.diagnosticColors[1]
	executionLine := 0
	if m.debug.project == project && m.debug.view.State == debugger.Stopped {
		for _, frame := range m.debug.view.Frames {
			if frame.ID == m.debug.view.FrameID && path.Clean(strings.ReplaceAll(frame.Source.Path, "\\", "/")) == paint.filename {
				executionLine = frame.Line
				break
			}
		}
	}
	for visual := m.editor.firstLine; visual < m.editor.lastLine; visual++ {
		line := m.editor.sourceLines[visual-m.editor.firstLine]
		if line == 0 {
			continue
		}
		_, _, row, _ := scene.TextLineRange2D(text, visual)
		y := transform.Translation.Y.Value + row.Y
		if index, exists := slices.BinarySearchFunc(bps, line, func(bp pencodeBreakpoint, line int) int { return bp.line - line }); exists {
			shape := scene.RoundedRectShape2D(color, 4)
			if m.debug.project == project && m.debug.session != nil && m.debug.view.State < debugger.Ended {
				verified := m.debug.view.Breakpoints[paint.filename]
				if file.Dirty || index >= len(verified) || !verified[index].Verified {
					shape = scene.OutlinedRoundedRectShape2D(graphics.ColorRGBA{}, color, 4, 1.5)
				}
			}
			entity := editorSpriteEntity(world, &paint.dots, &used, m.editor.gutter, stack)
			paint.sprite(world, entity, 5, y+(text.LineHeight-8)/2, 8, 8, shape)
		}
		if line == executionLine {
			if !world.IsAlive(paint.execution) {
				pool, count := []ecs.Entity(nil), 0
				paint.execution = editorSpriteEntity(world, &pool, &count, m.editor.control, stack-1)
			}
			size, _ := world.Get[scene.Size2D](m.editor.control)
			background := m.workbenchTheme.diagnosticColors[2]
			background.A = .14
			world.SetIfChanged(paint.execution, scene.Visibility{Visible: true})
			paint.sprite(world, paint.execution, 0, y, size.Width, text.LineHeight, scene.RoundedRectShape2D(background, 0))
		}
	}
}

func editorSpriteEntity(world *module.Content, pool *[]ecs.Entity, used *int, parent ecs.Entity, stack scene.UIStackIndex) ecs.Entity {
	if *used == len(*pool) {
		bundle := ecs.NewBundle(8)
		bundle.Put(scene.UITransformFromXY(0, 0))
		bundle.Put(scene.UIGlobalTransform{})
		bundle.Put(scene.Parent{Entity: parent})
		bundle.Put(scene.AnchorTopLeft)
		bundle.Put(scene.Visibility{})
		bundle.Put(scene.NewSprite2D())
		bundle.Put(scene.Size2D{})
		bundle.Put(stack)
		*pool = append(*pool, world.Spawn(bundle))
	}
	entity := (*pool)[*used]
	*used++
	world.SetIfChanged(entity, scene.Visibility{Visible: true})
	world.SetIfChanged(entity, stack)
	return entity
}

func (paint *pencodeDebugPaint) sprite(world *module.Content, entity ecs.Entity, x, y, width, height float32, shape scene.Shape2D) {
	world.SetIfChanged(entity, scene.UITransformFromXY(x, y))
	world.SetIfChanged(entity, scene.Size2D{Width: width, Height: height})
	sprite := scene.NewSprite2D()
	sprite.Width, sprite.Height, sprite.Shape = width, height, shape
	world.SetIfChanged(entity, sprite)
}

func (paint *pencodeDebugPaint) dispose(world *module.Content) {
	for _, entity := range paint.dots {
		world.Despawn(entity)
	}
	world.Despawn(paint.execution)
	*paint = pencodeDebugPaint{}
}
