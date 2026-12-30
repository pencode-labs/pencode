package workbench

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/project"
	"github.com/onix-engine/onix/project/compiler"
	"github.com/onix-engine/onix/resource"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
)

// Load the launcher without a native window or a preinstalled workspace view.
func newPencodeTestLauncher(b testing.TB) (*onix.App, *Session) {
	b.Helper()
	return newPencodeTestLauncherWithHistory(b, nil)
}

func newPencodeTestLauncherWithHistory(b testing.TB, history *RecentProjects) (*onix.App, *Session) {
	b.Helper()
	b.Setenv("XDG_CONFIG_HOME", b.TempDir())
	b.Setenv("APPDATA", b.TempDir())
	var source fs.FS = os.DirFS("..")
	var compiled *project.CompiledProject
	var err error
	// Packaged resources let remote tests avoid reading encrypted source files.
	if packages := os.Getenv("ONIX_PERF_PACKAGES"); packages != "" {
		manager, openErr := resource.OpenManager(packages)
		if openErr != nil {
			b.Fatal(openErr)
		}
		b.Cleanup(func() { manager.Close() })
		source = manager
		compiled, err = project.ReadCompiledProject(source)
	} else {
		compiled, err = compiler.CompileProject(source, ".")
	}
	if err != nil {
		b.Fatal(err)
	}
	session := newPencodeTestSessionWithHistory(b, newPencodeBackend(b), history)
	registry := module.Registry{}
	if err := session.Register(&registry, source); err != nil {
		b.Fatal(err)
	}
	for _, id := range [...]project.SceneID{"main.json", "workspace.json"} {
		err := registry.RegisterScene(id, func() struct{} { return struct{}{} }, module.Lifecycle[struct{}]{
			OnMessage: func(c *module.Context, _ *struct{}, message module.Message) error {
				if message.Topic == "pencode.navigate" {
					workspace, _ := message.Value[bool]()
					target := project.SceneID("main.json")
					if workspace {
						target = "workspace.json"
					}
					return c.Switch(module.SceneSwitchRequest{Scene: target})
				}
				if message.Topic == "scene.switch.result" {
					result, _ := message.Value[module.SceneSwitchResult]()
					return result.Err
				}
				return nil
			},
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	app := onix.NewApp()
	b.Cleanup(app.Destroy)
	if err := app.InstallSystems[onix.UIControls](); err != nil {
		b.Fatal(err)
	}
	if err := app.InstallSystems[onix.UITextInput](); err != nil {
		b.Fatal(err)
	}
	if err := app.InstallSystems[onix.UIHTML](); err != nil {
		b.Fatal(err)
	}
	if err := session.InstallFrameSystems(app); err != nil {
		b.Fatal(err)
	}
	if _, err := app.LoadModules[module.FullContent](compiled, registry, module.Options{Source: source}); err != nil {
		b.Fatal(err)
	}
	session.active.model.app.GetViewport = func() (int, int) { return 1440, 900 }
	app.World.InsertResource(scene.ViewportSize{Width: 1440, Height: 900, ScaleFactor: 1})
	return app, session
}

// ONIX_PENCODE_PROFILE_PROJECT optionally selects a real project for profiling.
// The default fixture keeps the benchmark reproducible without a native window.
func newPencodeTestApp(b testing.TB) (*onix.App, *Session) {
	b.Helper()
	app, session := newPencodeTestLauncher(b)
	dir := os.Getenv("ONIX_PENCODE_PROFILE_PROJECT")
	if dir == "" {
		// Start the synthetic workspace with an empty tool catalog. Host
		// language servers otherwise publish diagnostics between test frames.
		session.active.model.builtinTools = &pencodeBuiltinTools{results: make(chan pencodeToolResult, 1)}
		dir = b.TempDir()
		body := "package demo\n" + strings.Repeat("// text to keep the editor layout representative\n", 200)
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(body), 0644); err != nil {
			b.Fatal(err)
		}
	}
	if err := loadProjectAndWait(b, session.active.model, dir); err != nil {
		b.Fatal(err)
	}
	for range 3 {
		if err := app.Modules().UpdateFrame(1.0 / 60); err != nil {
			b.Fatal(err)
		}
		if err := app.Modules().Dispatch(); err != nil {
			b.Fatal(err)
		}
	}
	waitPencodeProjectScan(b, session.active.model.activeProjectState(), func() {
		if err := app.Modules().UpdateFrame(1.0 / 60); err != nil {
			b.Fatal(err)
		}
		if err := app.Modules().Dispatch(); err != nil {
			b.Fatal(err)
		}
	})
	file := os.Getenv("ONIX_PENCODE_PROFILE_FILE")
	if file == "" {
		file = "main.go"
	}
	openFileAndWait(b, session.active.model, file)
	markPencodeRootDirtyByModel(session.active.model.fontResources, session.active.model)
	app.SetTargetFPS(0)
	for range 3 {
		if _, err := app.Step(); err != nil {
			b.Fatal(err)
		}
	}
	settlePencodeHighlight(b, session.active.model)
	app.RequestRender()
	if _, err := app.Step(); err != nil {
		b.Fatal(err)
	}
	b.Logf("project=%s file=%s bytes=%d", dir, session.active.model.activePath, len(session.active.model.activeContent()))
	return app, session
}

func BenchmarkPencodeOpenFileFrame(b *testing.B) {
	app, _ := newPencodeTestApp(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := app.Step(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPencodeOpenFileIdle(b *testing.B) {
	app, _ := newPencodeTestApp(b)
	app.SetRenderMode(onix.RenderOnDemand)
	app.SetIdleEnabled(true)
	if _, err := app.Step(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := app.Step(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPencodeCachedFileSwitch(b *testing.B) {
	dir := b.TempDir()
	for _, name := range []string{"main.go", "other.go"} {
		body := "package demo\n" + strings.Repeat("// cached file switching\n", 100) + "var Value = 42\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0644); err != nil {
			b.Fatal(err)
		}
	}
	b.Setenv("ONIX_PENCODE_PROFILE_PROJECT", dir)
	b.Setenv("ONIX_PENCODE_PROFILE_FILE", "main.go")
	app, session := newPencodeTestApp(b)
	model := session.active.model
	switchFile := func(name string) {
		openFileAndWait(b, model, name)
		model.finishSelectionRefresh(model.fontResources)
		app.RequestRender()
		if _, err := app.Step(); err != nil {
			b.Fatal(err)
		}
	}
	for _, name := range []string{"other.go", "main.go"} {
		switchFile(name)
		settlePencodeHighlight(b, model)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		switchFile("other.go")
		switchFile("main.go")
	}
}

func TestPencodeOpenFileIdleAndScroll(t *testing.T) {
	app, session := newPencodeTestApp(t)
	sourceWait(t, app, session.active.model)
	app.SetRenderMode(onix.RenderOnDemand)
	app.SetIdleEnabled(true)
	step := func() bool {
		t.Helper()
		rendered, err := app.Step()
		if err != nil {
			t.Fatal(err)
		}
		return rendered
	}
	step()
	if app.Modules().NeedsTick() {
		t.Fatal("idle workbench still requires continuous module ticks")
	}
	for range 10 {
		if step() {
			t.Fatal("unchanged open file rendered again")
		}
	}
	model := session.active.model
	editor := &model.editor
	textarea := model.fontResources.Mut[ui.Textarea](editor.control)
	textarea.ScrollY = 120
	// Wake with no elapsed time. The gutter must follow the scroll even
	// when this frame does not run a fixed update.
	app.SetTargetTPS(1)
	clock, _ := app.World.GetResource[*scene.Time]()
	fixed, _ := app.World.GetResource[*scene.FixedTime]()
	tick := fixed.Frame
	clock.Set(0, clock.Elapsed, clock.Frame)
	app.RequestRender()
	if !step() {
		t.Fatal("scroll did not wake the app")
	}
	if fixed.Frame != tick {
		t.Fatal("expected a scroll frame between fixed updates")
	}
	text, _ := model.fontResources.Get[scene.Text2D](editor.text)
	transform, _ := model.fontResources.Get[scene.UITransform](editor.text)
	numbers, _ := model.fontResources.Get[scene.UITransform](editor.numbers)
	if textarea.ScrollY == 0 || editor.firstLine == 0 || numbers.Translation.Y.Value != transform.Translation.Y.Value+float32(editor.firstLine)*text.LineHeight {
		t.Fatal("line numbers lagged behind textarea scroll")
	}
	if step() {
		t.Fatal("scroll prevented the app returning to idle")
	}
	if allocs := testing.AllocsPerRun(100, func() { step() }); allocs != 0 {
		t.Fatalf("idle allocated %g times", allocs)
	}
	// Exercise the real one-shot app wake without waiting for wall-clock idle.
	spans := slices.Clone(model.highlightScratch)
	model.syntaxMemoryDue = time.Now().Add(-time.Millisecond)
	app.WakeAt(model.syntaxMemoryDue)
	step()
	if !model.syntaxMemoryDue.IsZero() || step() {
		t.Fatal("syntax reclamation failed to complete or kept the app rendering")
	}
	if model.highlightRequest.file != nil || !slices.Equal(spans, model.highlightScratch) {
		t.Fatal("idle reclamation retained the parser or changed visible highlighting")
	}
}

func TestPencodeSyntaxMemoryReleaseDeadline(t *testing.T) {
	var wake time.Time
	model := workspaceModel{app: &module.Host{WakeAt: func(deadline time.Time) { wake = deadline }}}
	model.scheduleSyntaxMemoryRelease()
	first := model.syntaxMemoryDue
	if first.IsZero() || wake != first {
		t.Fatal("syntax reclamation did not schedule an idle wake")
	}
	model.syntaxMemoryDue = first.Add(time.Second)
	model.releaseIdleSyntaxMemory(first)
	if wake != model.syntaxMemoryDue {
		t.Fatal("earlier wake lost the postponed reclamation deadline")
	}
	model.releaseIdleSyntaxMemory(model.syntaxMemoryDue)
	if !model.syntaxMemoryDue.IsZero() {
		t.Fatal("completed reclamation kept an active deadline")
	}
	wake = time.Time{}
	if allocs := testing.AllocsPerRun(100, func() { model.releaseIdleSyntaxMemory(first) }); allocs != 0 || !wake.IsZero() {
		t.Fatal("idle reclamation continued scheduling or allocating after completion")
	}
}
