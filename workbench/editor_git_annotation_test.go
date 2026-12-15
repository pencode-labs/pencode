package workbench

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
)

func TestGitAnnotationGutter(t *testing.T) {
	r := sourceTestRepository(t)
	const name = "nested/src/sample.txt"
	sourceTestWrite(t, r, name, "one\ntwo\nthree\n")
	sourceTestGit(t, r, "-C", "nested", "init", "-b", "main")
	sourceTestGit(t, r, "-C", "nested", "add", ".")
	commit := func(author, message string) {
		sourceTestGit(t, r, "-C", "nested", "-c", "user.name="+author, "-c", "user.email=test@example.invalid", "commit", "--no-gpg-sign", "-am", message)
	}
	commit("杨家成", "original lines")
	sourceTestWrite(t, r, name, "one\nchanged\nthree\n")
	commit("卓弘", "middle line")
	const untracked = "nested/src/new.txt"
	sourceTestWrite(t, r, untracked, "untracked without newline")
	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", name)
	app, m, _, state := languageInteractionFixture(t)
	world := m.fontResources
	before := editorContextBounds(t, m, "editor-gutter")
	toggle := func() {
		t.Helper()
		fileContextRightClick(t, app, m, state, "editor-gutter")
		menu := editorContextBounds(t, m, "lsp-context")
		if !m.languageUI.contextGutter || menu.Height > 60 || menu.Width < 70 || menu.Width > 180 {
			t.Fatalf("expected a compact single-action gutter menu, got %+v", menu)
		}
		editorContextClick(t, app, m, state, gitAnnotationRef)
	}
	wait := func(lines int) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			languageInteractionStep(t, app)
			a := m.editor.git
			if a == nil {
				t.Fatal("gutter annotation command did not enable annotations")
			}
			if a.result.err != nil {
				t.Fatal(a.result.err)
			}
			if a.query.source == m.activeSnapshot() && len(a.result.lines) == lines && a.result.serial != 0 {
				languageInteractionStep(t, app) // Apply the width measured from the Git result.
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("missing annotations: %s", m.editor.git.status.label)
	}
	toggle()
	wait(3)
	a := m.editor.git
	gutter := editorContextBounds(t, m, "editor-gutter")
	if gutter.Width <= before.Width || editorContextBounds(t, m, "editor").X != gutter.X+gutter.Width {
		t.Fatal("annotation lane did not reserve space before the editor")
	}
	labels := world.Ref[scene.Text2D](a.paint.labels)
	rows := strings.Split(labels.Value.String(), "\n")
	if len(rows) != 3 || !strings.HasSuffix(rows[0], "杨家成") || !strings.HasSuffix(rows[1], "卓弘") || rows[0] != rows[2] {
		t.Fatalf("annotation labels: %q", labels.Value)
	}
	assertWidth := func(label string) {
		t.Helper()
		textWidth, _, ok := scene.MeasureTextValue2D(world.Ref[scene.Text2D](m.editor.text), label)
		want := float32(math.Ceil(float64(textWidth))) + 2*gitAnnotationPadding
		if got := editorContextBounds(t, m, "editor-gutter").Width - before.Width; !ok || got != want {
			t.Fatalf("annotation lane width %g, want %g for %q", got, want, label)
		}
	}
	assertWidth(rows[0])
	scale := float64(m.settings.Zoom) / 100
	state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(gutter.X+before.Width+8) * scale, Y: float64(gutter.Y+labels.LineHeight*1.5) * scale})
	languageInteractionStep(t, app)
	m.syncTooltip(world, m.tooltip.due)
	if !m.tooltip.open || !strings.Contains(m.tooltip.text, "middle line") || !strings.Contains(m.tooltip.text, sourceTestGit(t, r, "-C", "nested", "rev-parse", "HEAD")) {
		t.Fatalf("missing hovered commit: %q", m.tooltip.text)
	}
	m.updateActiveContent("new line\none\nchanged\nthree\n")
	m.setEditorValueAndCaret(world, m.activeContent(), 0)
	wait(4)
	item, _ := a.annotation(1)
	if item.label != m.tr("未提交") || a.result.lines[1] != a.result.lines[3] {
		t.Fatalf("unsaved insertion: %q %+v", item.label, a.result.lines)
	}
	m.updateActiveContent(strings.Repeat("wrapped ", 100) + "\none\nchanged\nthree\n")
	m.setEditorValueAndCaret(world, m.activeContent(), 0)
	wait(4)
	painted := strings.Split(world.Ref[scene.Text2D](a.paint.labels).Value.String(), "\n")
	continuations := 0
	for i, line := range m.editor.sourceLines {
		if line == 0 {
			continuations++
		}
		want, _ := a.annotation(line)
		got := ""
		if i < len(painted) {
			got = painted[i]
		}
		if got != want.label {
			t.Fatalf("visual row %d (source line %d): %q, want %q", i, line, got, want.label)
		}
	}
	if continuations == 0 {
		t.Fatal("long source line did not wrap")
	}
	if n := testing.AllocsPerRun(100, func() { m.editor.syncGutter(world, m.surface, m) }); n != 0 {
		t.Fatalf("warm annotation gutter allocated %g times", n)
	}
	m.openProjectFile(m.activeProjectState(), untracked)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	markPencodeRootDirtyByModel(world, m)
	languageInteractionStep(t, app)
	if world.Ref[scene.Visibility](a.paint.labels).Visible {
		t.Fatal("annotation labels leaked to a different tab")
	}
	toggle()
	wait(1)
	if line, _ := a.annotation(1); line.label != m.tr("未提交") {
		t.Fatalf("untracked line: %q", line.label)
	}
	assertWidth(m.tr("未提交"))
	m.selectTab(name)
	languageInteractionStep(t, app)
	wait(4)
	m.updateActiveContent("one\nchanged\nthree\n" + strings.Repeat("tail\n", 120))
	m.setEditorValueAndCaret(world, m.activeContent(), 0)
	wait(123)
	wheel := func(x, delta float64) float32 {
		state.Enqueue(input.Event{Kind: input.EventMouseMove, X: x * scale, Y: float64(gutter.Y+gutter.Height/2) * scale})
		state.Enqueue(input.Event{Kind: input.EventMouseWheel, WheelY: delta})
		languageInteractionStep(t, app)
		return world.Ref[engineui.Textarea](m.editor.control).ScrollY
	}
	editorX := float64(editorContextBounds(t, m, "editor").X + 24)
	annotationX := float64(gutter.X + before.Width + 8)
	step := wheel(editorX, -1)
	if step <= 0 || wheel(annotationX, 1) != 0 || wheel(annotationX, -1) != step {
		t.Fatalf("wheel over the annotation did not match the editor's scroll step %g", step)
	}
	if m.editor.sourceLines[0] <= 3 || !strings.HasPrefix(world.Ref[scene.Text2D](a.paint.labels).Value.String(), m.tr("未提交")) {
		t.Fatal("annotation and line numbers did not follow the scrolled code")
	}
	toggle()
	languageInteractionStep(t, app)
	if m.activeFile().gitAnnotated || editorContextBounds(t, m, "editor-gutter") != before {
		t.Fatal("hiding annotations did not restore the gutter")
	}
}
