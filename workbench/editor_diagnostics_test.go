package workbench

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/onix-engine/onix"
	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/render"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/lsp"
	"github.com/pencode-labs/pencode/peb"
)

func TestPencodeEditorDiagnosticsSurviveTabSwitch(t *testing.T) {
	app, model, provider, _ := languageInteractionFixture(t)
	app.SetRenderMode(onix.RenderOnDemand)
	app.SetIdleEnabled(true)
	world, file := model.fontResources, model.activeFile()
	model.bottom.active = pencodePanelProblems
	markPencodeRootDirtyByModel(world, model)
	const message = "invalid package declaration"
	raw, err := json.Marshal(lsp.PublishDiagnosticsParams{URI: model.languages.documents[file].uri, Diagnostics: []lsp.Diagnostic{{
		Severity: 1, Message: message, Range: lsp.Range{End: lsp.Position{Character: 7}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	model.languages.events <- pencodeLanguageEvent{session: provider, method: "textDocument/publishDiagnostics", params: raw}
	languageInteractionStep(t, app)
	paint := &model.editor.diagnostics
	assertPaint := func() {
		t.Helper()
		if len(paint.quads) == 0 || len(paint.waves) == 0 || len(paint.labels) == 0 {
			t.Fatal("missing diagnostic visuals")
		}
		if parent, _ := world.Get[scene.Parent](paint.root); parent.Entity != model.editor.control {
			t.Fatalf("diagnostic parent = %v, want editor control %v", parent.Entity, model.editor.control)
		}
		if label, _ := world.Get[scene.Text2D](paint.labels[0]); label.Value.String() != message {
			t.Fatalf("inline diagnostic = %q, want %q", label.Value.String(), message)
		}
		assertDiagnosticRenderItems(t, app, paint)
	}
	assertPaint()
	control, revision := model.editor.control, model.bottom.diagnosticRevision
	if err := model.applyExtensionUI("diagnostic-test", &extensions.ActionSession{}, peb.UI{
		ID: "chat", Title: "Chat", Kind: peb.EditorTab, View: &peb.EditorView{HTML: "<p>Chat</p>"},
	}); err != nil {
		t.Fatal(err)
	}
	markPencodeRootDirtyByModel(world, model)
	languageInteractionStep(t, app)
	if world.IsAlive(control) {
		t.Fatal("extension tab did not unmount the editor control")
	}
	if visibility, _ := world.Get[scene.Visibility](paint.root); visibility.Visible {
		t.Fatal("diagnostics remained visible on the extension tab")
	}
	for entity, access := range world.Query[htmlui.Component[tabProps, struct{}]]() {
		props := access.Get().Props
		if props.Path == file.Path {
			handleTabEvent(&module.ContentEventContext[tabProps, struct{}]{World: world, Component: entity, Props: &props, Ref: "select"})
			break
		}
	}
	// HTML rebuilds the textarea before the editor can bind the document again.
	for range 3 {
		languageInteractionStep(t, app)
	}
	if model.bottom.diagnosticRevision != revision || model.activeFile() != file || !world.IsAlive(model.editor.control) {
		t.Fatal("expected the original diagnostics on a remounted editor control")
	}
	assertPaint()
}

func TestPencodeEditorDiagnosticsFromUnopenedProblem(t *testing.T) {
	for _, variant := range []string{"canonical URI", "escaped URI", "scrolled target"} {
		t.Run(variant, func(t *testing.T) {
			app, model, provider, _ := languageInteractionFixture(t)
			world, project := model.fontResources, model.activeProjectState()
			const filename = "unopened.go"
			content := "package demo\n\nfunc broken() { missing() }\n"
			line := 2
			if variant == "scrolled target" {
				content = strings.Repeat("// padding\n", 60) + content
				line += 60
			}
			resourceTestWrite(t, project, filename, content)
			uri := lsp.FileURI(filepath.Join(project.Path, filename))
			if variant == "escaped URI" {
				uri = lsp.URI(strings.Replace(string(uri), "unopened.go", "%75nopened.go", 1))
				if volume := filepath.VolumeName(project.Path); len(volume) == 2 && volume[1] == ':' {
					uri = lsp.URI(strings.Replace(string(uri), volume, strings.ToLower(volume[:1])+"%3a", 1))
				}
			}
			diagnostic := lsp.Diagnostic{Severity: 1, Message: "undefined: missing", Range: lsp.Range{
				Start: lsp.Position{Line: line, Character: 16}, End: lsp.Position{Line: line, Character: 23},
			}}
			raw, err := json.Marshal(lsp.PublishDiagnosticsParams{URI: uri, Diagnostics: []lsp.Diagnostic{diagnostic}})
			if err != nil {
				t.Fatal(err)
			}
			model.languages.events <- pencodeLanguageEvent{session: provider, method: "textDocument/publishDiagnostics", params: raw}
			model.bottom.active = pencodePanelProblems
			markPencodeRootDirtyByModel(world, model)
			languageInteractionStep(t, app)
			clicked := false
			for _, access := range world.Query[htmlui.Component[pencodeProblemProps, struct{}]]() {
				props := access.Get().Props
				if props.Problem.location.URI == uri {
					handleProblemEvent(&module.ContentEventContext[pencodeProblemProps, struct{}]{World: world, Props: &props, Ref: "problem"})
					clicked = true
				}
			}
			if !clicked {
				t.Fatal("missing problem row")
			}
			if err := awaitFileIO(t, model); err != nil {
				t.Fatal(err)
			}
			if model.activeFile() == nil || model.activeFile().Path != filename {
				t.Fatal("problem click did not open its file")
			}
			// The first editor layout can precede the next LSP document sync.
			model.editor.syncText(world, model.surface, model)
			model.editor.diagnostics.sync(world, model)
			assertPaint := func() {
				t.Helper()
				paint := &model.editor.diagnostics
				if len(paint.ranges) != 1 || len(paint.quads) == 0 || len(paint.waves) == 0 || len(paint.labels) == 0 {
					t.Fatalf("jump lost cached diagnostic: ranges=%d waves=%d labels=%d", len(paint.ranges), len(paint.waves), len(paint.labels))
				}
				label, _ := world.Get[scene.Text2D](paint.labels[0])
				if label.Value.String() != diagnostic.Message {
					t.Fatalf("inline error = %q", label.Value.String())
				}
			}
			if len(model.editor.diagnostics.ranges) != 1 {
				t.Fatal("cached diagnostic requires an LSP document")
			}
			languageInteractionStep(t, app)
			// Later procedural UI creation must not renumber editor decorations.
			world.Spawn(ecs.NewBundle(0))
			for range 3 {
				languageInteractionStep(t, app)
			}
			assertPaint()
			paint := &model.editor.diagnostics
			textStack, _ := world.Get[scene.UIStackIndex](model.editor.text)
			for _, entity := range []ecs.Entity{paint.waves[0], paint.labels[0]} {
				stack, _ := world.Get[scene.UIStackIndex](entity)
				if stack <= textStack {
					t.Fatalf("diagnostic was moved behind the editor after idle frames: stack=%d text=%d", stack, textStack)
				}
			}
			assertDiagnosticRenderItems(t, app, paint)
		})
	}
}

func assertDiagnosticRenderItems(t *testing.T, app *onix.App, paint *pencodeDiagnosticPaint) {
	t.Helper()
	if err := scene.SyncUIGlobalTransformSystem("").Run(app.World); err != nil {
		t.Fatal(err)
	}
	canvas := graphics.NewCanvas2D(nil, 1440, 900)
	graphics.BindFrame(app.World, canvas)
	scene.RegisterSpriteRenderer2D(app.World)
	scene.RegisterTextRenderer2D(app.World)
	if err := scene.ExtractRender2DSystem("").Run(app.World); err != nil {
		t.Fatal(err)
	}
	rendered, _ := app.World.GetResource[*scene.RenderWorld]()
	for _, entity := range []ecs.Entity{paint.quads[0], paint.waves[0], paint.labels[0]} {
		found := false
		for _, item := range rendered.Items2D {
			found = found || ecs.Entity(reflect.ValueOf(item).FieldByName("entity").Uint()) == entity
		}
		if !found {
			t.Fatalf("diagnostic visual %d was culled from the final render output", entity)
		}
	}
}

func TestPencodeEditorDiagnosticsFadeUnusedCode(t *testing.T) {
	app, model, provider, _ := languageInteractionFixture(t)
	world, file := model.fontResources, model.activeFile()
	const content = "package demo\n\nfunc f() { used := \"🙂\"; unused := 123; _ = used }\n"
	file.contentSnapshot = snapshotText(content)
	model.setEditorValueAndCaret(world, content, 0)
	model.syncLanguageDocuments()
	markPencodeRootDirtyByModel(world, model)
	languageInteractionStep(t, app)
	doc := model.languages.documents[file]
	start, end := strings.Index(content, "unused")+1, strings.Index(content, "; _")
	position := func(offset int) lsp.Position {
		t.Helper()
		pos, err := lsp.PositionAt(content, offset, lsp.UTF16)
		if err != nil {
			t.Fatal(err)
		}
		return pos
	}
	hint := lsp.Diagnostic{Severity: lsp.DiagnosticSeverityHint, Message: "unused variable", Range: lsp.Range{Start: position(start), End: position(end)}}
	publish := func(items ...lsp.Diagnostic) {
		t.Helper()
		raw, err := json.Marshal(lsp.PublishDiagnosticsParams{URI: doc.uri, Version: &doc.version, Diagnostics: items})
		if err != nil {
			t.Fatal(err)
		}
		model.languages.events <- pencodeLanguageEvent{session: provider, method: "textDocument/publishDiagnostics", params: raw}
		languageInteractionStep(t, app)
	}
	colorAt := func(spans []scene.TextSpan2D, offset int, foreground graphics.ColorRGBA) graphics.ColorRGBA {
		for _, span := range spans {
			if span.Start <= offset && offset < span.End {
				return span.Color
			}
		}
		return foreground
	}
	assertOpacity := func(faded bool) {
		t.Helper()
		value, _ := world.Get[scene.Text2D](model.editor.text)
		var base []scene.TextSpan2D
		if model.highlightedContent == value.Value {
			base = model.highlightScratch
		}
		for offset := start - 1; offset <= end; offset++ {
			expected := colorAt(base, offset, value.Color)
			if faded && start <= offset && offset < end {
				expected.A *= model.workbenchTheme.unusedOpacity
			}
			if actual := colorAt(value.Spans, offset, value.Color); actual != expected {
				t.Fatalf("color at byte %d = %+v, want %+v", offset, actual, expected)
			}
		}
	}
	publish(hint)
	assertOpacity(false)
	hint.Tags = []int{lsp.DiagnosticTagUnnecessary}
	publish(hint)
	assertOpacity(true)
	paint := &model.editor.diagnostics
	if len(model.bottom.problems) != 1 || len(paint.ranges) != 0 || paint.key.file != nil {
		t.Fatal("unused hint should appear in Problems and fade inline")
	}
	value, _ := world.Get[scene.Text2D](model.editor.text)
	base := model.highlightScratch
	key := pencodeOverlayPaintKey(model, value.Value, base, 0, 0)
	if allocations := testing.AllocsPerRun(100, func() {
		paint.fadeUnused(model, value.Color, base, key)
	}); allocations != 0 {
		t.Fatalf("cached unused decorations allocated %g times", allocations)
	}
	overlap := hint
	overlap.Range.Start = position(start + 1)
	overlap.Severity = 2
	publish(hint, overlap)
	assertOpacity(true)
	if len(paint.ranges) != 1 || paint.key.file != file {
		t.Fatal("unused warning lost its diagnostic decorations")
	}
	hint.Tags = nil
	publish(hint)
	assertOpacity(false)
	publish()
	assertOpacity(false)
}

func TestPencodeEditorDiagnosticDecorations(t *testing.T) {
	app, model, provider, _ := languageInteractionFixture(t)
	world := model.fontResources
	file := model.activeFile()
	file.contentSnapshot = snapshotText("\t中文🙂 := sourceCommand(ctx)\nnext()\n")
	model.setEditorValueAndCaret(world, file.content(), 0)
	model.syncLanguageDocuments()
	markPencodeRootDirtyByModel(world, model)
	languageInteractionStep(t, app)
	doc := model.languages.documents[file]
	start := strings.Index(file.content(), "sourceCommand")
	position, _ := lsp.PositionAt(file.content(), start, lsp.UTF16)
	end, _ := lsp.PositionAt(file.content(), start+len("sourceCommand"), lsp.UTF16)
	diagnostic := lsp.Diagnostic{Severity: 1, Message: "undefined: sourceCommand", Range: lsp.Range{Start: position, End: end}}
	publish := func(items []lsp.Diagnostic, version int) {
		t.Helper()
		raw, err := json.Marshal(lsp.PublishDiagnosticsParams{URI: doc.uri, Version: &version, Diagnostics: items})
		if err != nil {
			t.Fatal(err)
		}
		model.languages.events <- pencodeLanguageEvent{session: provider, method: "textDocument/publishDiagnostics", params: raw}
		languageInteractionStep(t, app)
	}
	publish([]lsp.Diagnostic{diagnostic}, doc.version)
	paint := &model.editor.diagnostics
	if len(paint.ranges) != 1 || paint.ranges[0].start != start || paint.ranges[0].end != start+len("sourceCommand") {
		t.Fatalf("UTF-16 diagnostic range = %+v", paint.ranges)
	}
	if len(paint.quads) != 1 || len(paint.waves) != 1 || len(paint.labels) != 1 {
		t.Fatalf("missing background, waves or label: quads=%d waves=%d labels=%d", len(paint.quads), len(paint.waves), len(paint.labels))
	}
	background, ok := world.Get[scene.Sprite2D](paint.quads[0])
	size, _ := world.Get[scene.Size2D](model.editor.control)
	if !ok || background.Width != size.Width || background.Shape.Fill.A != paint.key.colors[1].A*.1 {
		t.Fatalf("full row background = %+v", background)
	}
	label, _ := world.Get[scene.Text2D](paint.labels[0])
	if label.Value.String() != diagnostic.Message || label.Color != paint.key.colors[1] || label.Font != model.codeFont() {
		t.Fatalf("inline error label = %+v", label)
	}
	up, _ := world.Get[scene.UITransform](paint.waves[0])
	wave, _ := world.Get[scene.Sprite2D](paint.waves[0])
	if up.Rotation != 0 || wave.Height != 3 ||
		math.Abs(float64((wave.Texture.MaxU-wave.Texture.U)*6-wave.Width)) > .01 {
		t.Fatal("underline does not repeat VS Code's 6x3 decoration")
	}
	t.Run("GPU submission", func(t *testing.T) {
		driver := &pencodeDiagnosticDrawDriver{pencodeIconDriver: pencodeIconDriver{
			pixels: make(map[render.TextureHandle][]byte), descriptors: make(map[render.TextureHandle]render.TextureDescriptor),
		}}
		device, err := render.NewDevice(driver)
		if err != nil {
			t.Fatal(err)
		}
		defer device.Destroy()
		// Use the canvas's device explicitly, including textures decoded before it existed.
		canvas := graphics.NewCanvas2D(device, 1440, 900)
		canvas.BindTexture(wave.Texture)
		canvas.DrawTintedAffine([6]float32{wave.Width, 0, 0, 0, wave.Height, 0},
			[6]float32{wave.Texture.MaxU - wave.Texture.U, 0, wave.Texture.U, 0, 1, 0}, wave.Tint, 1, [4][4]float32{})
		if err := canvas.FinishFrame(); err != nil {
			t.Fatal(err)
		}
		if driver.instances != 1 {
			t.Fatalf("submitted diagnostic instances = %d, want 1", driver.instances)
		}
		handle, err := wave.Texture.RenderHandleFor(device)
		if err != nil {
			t.Fatal(err)
		}
		backing, err := paint.waveTexture.RenderHandleFor(device)
		if err != nil {
			t.Fatal(err)
		}
		if !handle.Valid() || handle != backing {
			t.Fatal("wave view lost its backing GPU texture")
		}
		if descriptor := driver.descriptors[handle]; descriptor.WrapU != render.TextureAddressRepeat || descriptor.Width != 24 || descriptor.Height != 12 {
			t.Fatalf("wave GPU texture = %+v", descriptor)
		}
	})
	text := world.Mut[scene.Text2D](model.editor.text)
	var offsets = [2]int{start, start + len("sourceCommand")}
	var widths [2]float32
	if !scene.MeasureTextLineOffsets2D(text, strings.TrimSuffix(strings.Split(file.content(), "\n")[0], "\r"), offsets[:], widths[:]) || math.Abs(float64(up.Translation.X.Value-paint.key.x-widths[0])) > .1 {
		t.Fatal("wave does not align with the diagnostic after tabs and Unicode")
	}
	if allocations := testing.AllocsPerRun(100, func() { paint.sync(world, model) }); allocations != 0 {
		t.Fatalf("unchanged diagnostics allocated %g times", allocations)
	}
	// Native scroll moves the wave and label together in the same layout pass.
	world.Mut[scene.UITransform](model.editor.text).Translation.Y.Value -= 5
	paint.sync(world, model)
	scrolled, _ := world.Get[scene.UITransform](paint.waves[0])
	if scrolled.Translation.Y.Value != up.Translation.Y.Value-5 {
		t.Fatal("diagnostic did not follow native scroll")
	}
	if allocations := testing.AllocsPerRun(100, func() {
		position := world.Mut[scene.UITransform](model.editor.text)
		position.Translation.Y.Value = -5 - position.Translation.Y.Value
		paint.sync(world, model)
	}); allocations != 0 {
		t.Fatalf("warm diagnostic scrolling allocated %g times", allocations)
	}
	for _, zoom := range []int{150, 70, 100} {
		model.setZoom(world, zoom)
		markPencodeRootDirtyByModel(world, model)
		languageInteractionStep(t, app)
		source, _ := world.Get[scene.Text2D](model.editor.text)
		label, _ := world.Get[scene.Text2D](paint.labels[0])
		if paint.key.layout.fontSize != source.FontSize || label.FontSize != source.FontSize || label.DPI != source.DPI {
			t.Fatalf("diagnostic did not follow zoom %d", zoom)
		}
	}
	publish(nil, doc.version-1)
	if visible, _ := world.Get[scene.Visibility](paint.root); !visible.Visible {
		t.Fatal("stale diagnostics cleared current decorations")
	}
	publish(nil, doc.version)
	if visible, _ := world.Get[scene.Visibility](paint.root); visible.Visible {
		t.Fatal("cleared diagnostics left decorations visible")
	}
	for _, entity := range append(append(slices.Clone(paint.quads), paint.labels...), paint.waves...) {
		if visible, _ := world.Get[scene.Visibility](entity); visible.Visible {
			t.Fatal("cleared diagnostics left a native visual visible")
		}
	}
	for _, severity := range []int{2, 3, 4, 0} {
		diagnostic.Severity = severity
		publish([]lsp.Diagnostic{diagnostic}, doc.version)
		if len(paint.ranges) != 1 || len(paint.quads) != 1 || len(paint.waves) != 1 || len(paint.labels) != 1 {
			t.Fatalf("severity %d did not reuse diagnostic decorations", severity)
		}
		color := model.workbenchTheme.diagnosticColors[severity]
		fill := color
		fill.A *= .1
		background, _ := world.Get[scene.Sprite2D](paint.quads[0])
		wave, _ := world.Get[scene.Sprite2D](paint.waves[0])
		label, _ := world.Get[scene.Text2D](paint.labels[0])
		if background.Shape.Fill != fill || wave.Tint != color || label.Color != color || label.Value.String() != diagnostic.Message {
			t.Fatalf("severity %d has incorrect decoration colors: background=%+v wave=%+v label=%+v", severity, background.Shape.Fill, wave.Tint, label.Color)
		}
		for _, entity := range []ecs.Entity{paint.root, paint.quads[0], paint.waves[0], paint.labels[0]} {
			if visible, _ := world.Get[scene.Visibility](entity); !visible.Visible {
				t.Fatalf("severity %d decoration is hidden", severity)
			}
		}
		if allocations := testing.AllocsPerRun(100, func() {
			paint.sync(world, model)
			position := world.Mut[scene.UITransform](model.editor.text)
			position.Translation.Y.Value = -5 - position.Translation.Y.Value
			paint.sync(world, model)
		}); allocations != 0 {
			t.Fatalf("severity %d warm diagnostic rendering allocated %g times", severity, allocations)
		}
	}
	diagnostic.Severity = 1
	diagnostic.Range.End = diagnostic.Range.Start
	publish([]lsp.Diagnostic{diagnostic}, doc.version)
	if visible, _ := world.Get[scene.Visibility](paint.root); !visible.Visible {
		t.Fatal("empty diagnostic range was not marked")
	}
	model.settingsOpen = true
	paint.sync(world, model)
	if visible, _ := world.Get[scene.Visibility](paint.root); visible.Visible {
		t.Fatal("diagnostic remains visible outside the text editor")
	}
}

func TestPencodeEditorDiagnosticSeverityPriority(t *testing.T) {
	app, model, provider, _ := languageInteractionFixture(t)
	world := model.fontResources
	file := model.activeFile()
	file.contentSnapshot = snapshotText("hint warning information error\n")
	model.setEditorValueAndCaret(world, file.content(), 0)
	model.syncLanguageDocuments()
	markPencodeRootDirtyByModel(world, model)
	languageInteractionStep(t, app)
	doc := model.languages.documents[file]
	items := []lsp.Diagnostic{
		{Severity: 4, Message: "hint", Range: lsp.Range{End: lsp.Position{Character: 29}}},
		{Severity: 2, Message: "warning", Range: lsp.Range{Start: lsp.Position{Character: 5}, End: lsp.Position{Character: 12}}},
		{Severity: 3, Message: "information", Range: lsp.Range{Start: lsp.Position{Character: 13}, End: lsp.Position{Character: 24}}},
		{Severity: 1, Message: "error", Range: lsp.Range{Start: lsp.Position{Character: 25}, End: lsp.Position{Character: 30}}},
	}
	paint := &model.editor.diagnostics
	for _, severity := range []int{1, 2, 3, 4} {
		model.setProblems(provider, doc.uri, items)
		paint.sync(world, model)
		if len(paint.ranges) != len(items) || len(paint.quads) != 1 || len(paint.labels) != 1 || len(paint.waves) < len(items) {
			t.Fatalf("mixed severity decorations: ranges=%d backgrounds=%d labels=%d waves=%d", len(paint.ranges), len(paint.quads), len(paint.labels), len(paint.waves))
		}
		color := model.workbenchTheme.diagnosticColors[severity]
		fill := color
		fill.A *= .1
		background, _ := world.Get[scene.Sprite2D](paint.quads[0])
		label, _ := world.Get[scene.Text2D](paint.labels[0])
		message := [...]string{"", "error", "warning", "information", "hint"}[severity]
		if background.Shape.Fill != fill || label.Color != color || label.Value.String() != message {
			t.Fatalf("row did not prioritize severity %d: background=%+v label=%+v", severity, background.Shape.Fill, label)
		}
		for i, diagnostic := range paint.ranges {
			wave, _ := world.Get[scene.Sprite2D](paint.waves[i])
			if wave.Tint != model.workbenchTheme.diagnosticColors[diagnostic.severity] {
				t.Fatalf("severity %d lost its underline color", diagnostic.severity)
			}
		}
		last, _ := world.Get[scene.Sprite2D](paint.waves[len(items)-1])
		if last.Tint != color {
			t.Fatal("overlapping underlines did not prioritize the most severe diagnostic")
		}
		for _, entity := range paint.waves[len(items):] {
			if visible, _ := world.Get[scene.Visibility](entity); visible.Visible {
				t.Fatal("removed diagnostic left a visible underline")
			}
		}
		// A palette update must repaint even when the error color is unchanged.
		model.workbenchTheme.diagnosticColors[severity].R *= .5
		paint.sync(world, model)
		label, _ = world.Get[scene.Text2D](paint.labels[0])
		if label.Color != model.workbenchTheme.diagnosticColors[severity] {
			t.Fatalf("severity %d retained a stale theme color", severity)
		}
		items = slices.DeleteFunc(items, func(item lsp.Diagnostic) bool { return item.Severity == severity })
	}
}

type pencodeDiagnosticDrawDriver struct {
	pencodeIconDriver
	instances int
}

func (*pencodeDiagnosticDrawDriver) BeginFrame(render.Color) error    { return nil }
func (*pencodeDiagnosticDrawDriver) SetBlend(render.BlendState) error { return nil }
func (driver *pencodeDiagnosticDrawDriver) DrawSprites(batch render.SpriteBatch) error {
	for _, draw := range batch.Draws {
		for slot := range render.SpriteTextureSlots {
			handle := draw.TextureAt(slot)
			if _, ok := driver.descriptors[handle]; !handle.Valid() || !ok {
				return fmt.Errorf("invalid diagnostic texture handle %s", handle)
			}
		}
	}
	driver.instances += len(batch.Instances)
	return nil
}

func TestPencodeEditorDiagnosticsWrappedRange(t *testing.T) {
	app, model, provider, _ := languageInteractionFixture(t)
	world := model.fontResources
	file := model.activeFile()
	file.contentSnapshot = snapshotText(strings.Repeat("unknown value ", 12) + "\nnext()\n")
	model.setEditorValueAndCaret(world, file.content(), 0)
	model.syncLanguageDocuments()
	model.settings.EditorWidth = 20
	markPencodeRootDirtyByModel(world, model)
	languageInteractionStep(t, app)
	doc := model.languages.documents[file]
	message := "unnecessary type argument: " + strings.Repeat("类型", 22)
	// The exclusive endpoint at the next line must not paint that line.
	model.setProblems(provider, doc.uri, []lsp.Diagnostic{{Severity: 1, Message: message, Range: lsp.Range{End: lsp.Position{Line: 1}}}})
	editor := &model.editor
	for _, viewport := range []int{1440, 800, 1440} {
		model.app.GetViewport = func() (int, int) { return viewport, 900 }
		app.World.InsertResource(scene.ViewportSize{Width: float32(viewport), Height: 900, ScaleFactor: 1})
		for _, camera := range app.World.Query[scene.Camera]().All {
			camera.Mut().UpdateViewport(viewport, 900)
		}
		markPencodeRootDirtyByModel(world, model)
		languageInteractionStep(t, app)
		paint := &editor.diagnostics
		text := world.Mut[scene.Text2D](editor.text)
		nextLine := scene.TextLineCount2D(text) - 2
		if nextLine <= 1 || len(paint.labels) != 1 || len(paint.waves) < nextLine || len(paint.quads) < nextLine {
			t.Fatalf("width %d: source rows=%d labels=%d underlines=%d", viewport, nextLine, len(paint.labels), len(paint.waves))
		}
		_, _, lastSource, _ := scene.TextLineRange2D(text, nextLine-1)
		_, _, nextSource, _ := scene.TextLineRange2D(text, nextLine)
		if visibility, _ := world.Get[scene.Visibility](paint.quads[nextLine-1]); !visibility.Visible {
			t.Fatal("last wrapped source row lost its diagnostic highlight")
		}
		for _, quad := range paint.quads[nextLine:] {
			if visibility, _ := world.Get[scene.Visibility](quad); visibility.Visible {
				t.Fatal("exclusive range endpoint highlighted the next source line")
			}
		}
		entity := paint.labels[0]
		label := world.Mut[scene.Text2D](entity)
		position, _ := world.Get[scene.UITransform](entity)
		control, _ := world.Get[scene.Size2D](editor.control)
		width, height, _ := scene.MeasureText2D(label)
		if label.Value.String() != message || position.Translation.X.Value+width > control.Width {
			t.Fatalf("width %d: diagnostic is clipped or missing text", viewport)
		}
		y := position.Translation.Y.Value - paint.key.y
		closeTo := func(a, b float32) bool { return math.Abs(float64(a-b)) < .05 }
		if viewport == 800 {
			if scene.TextLineCount2D(label) <= 1 || !closeTo(y, lastSource.Y+lastSource.Height) || !closeTo(y+height, nextSource.Y) {
				t.Fatalf("diagnostic rows overlap source: message=[%g,%g] source=[%g,%g]", y, y+height, lastSource.Y, nextSource.Y)
			}
			numbers := world.Mut[scene.Text2D](editor.numbers)
			start, end, _, _ := scene.TextLineRange2D(numbers, int(nextSource.Y/text.LineHeight+.5))
			if numbers.Value.Slice(start, end) != "2" || editorLineAtY(text, y+1) != -1 {
				t.Fatal("diagnostic rows shifted the gutter or became clickable source lines")
			}
		} else if scene.TextLineCount2D(label) != 1 || !closeTo(y, lastSource.Y) || !closeTo(nextSource.Y, lastSource.Y+lastSource.Height) {
			t.Fatalf("width %d: diagnostic=(%g,%g %gx%g) source=%+v next=%+v", viewport, position.Translation.X.Value, y, width, height, lastSource, nextSource)
		}
	}
}
