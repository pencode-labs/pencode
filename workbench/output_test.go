package workbench

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/output"
)

func TestOutputLongLines(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	p := &m.bottom
	p.source = m.outputStore().Channel("Extension: test")
	path := "/workspace/" + strings.Repeat("很长的路径/", 10) + "source.go"
	message := "启动 cwd=" + path + "  socket=" + path + "/control.sock"
	summary := compactOutputPaths(message)
	if strings.Count(summary, "…") != 2 || !strings.Contains(summary, "source.go  socket=") || !utf8.ValidString(summary) {
		t.Fatal(summary)
	}
	_, _ = p.source.Write([]byte("[DEBUG] " + message + "\n[INFO] " + strings.Repeat("日志内容 ", 90) + "\n"))
	editorContextClick(t, app, m, state, "status-output")
	row := p.logs.list.clicks[1]
	if r := editorContextBounds(t, m, row); r.Height <= outputRowHeight {
		t.Fatalf("long line was clipped: %+v", r)
	}
	editorContextClick(t, app, m, state, "output-wrap")
	if r := editorContextBounds(t, m, row); r.Height != outputRowHeight {
		t.Fatalf("wrap toggle did not collapse the row: %+v", r)
	}
	editorContextClick(t, app, m, state, "output-row-1")
	detail, ok := m.fontResources.HTMLControl(m.surface, "output-detail")
	if !ok || htmlui.ControlValue(app.World, detail) != "[DEBUG] "+message {
		t.Fatal("long path lost its original text")
	}
}

func TestOutputLogColumns(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	world, p := m.fontResources, &m.bottom
	p.source = m.outputStore().Channel("Extension: codex")
	const lines = "[INFO] 启动\n[DEBUG] socket=/tmp/pipe\n[WARN] retry\n[ERROR] Connection failed\n"
	_, _ = p.source.Write([]byte(lines))
	editorContextClick(t, app, m, state, "status-output")
	v := &p.logs
	if len(v.rows) != 4 || v.errors != "1" || v.warnings != "1" || v.rows[2].Message != "retry" {
		t.Fatalf("unexpected rows %+v", v.rows)
	}
	get := func(i int) string {
		t.Helper()
		return "output-row-" + strconv.FormatUint(v.rows[i].ID, 10)
	}
	first, second := editorContextBounds(t, m, get(0)), editorContextBounds(t, m, get(1))
	if first.Height != outputRowHeight || second.Y-first.Y != outputRowHeight {
		t.Fatalf("misaligned output rows %+v %+v", first, second)
	}
	editorContextClick(t, app, m, state, get(3))
	detail, ok := world.HTMLControl(m.surface, "output-detail")
	if !ok || htmlui.ControlValue(app.World, detail) != "[ERROR] Connection failed" {
		t.Fatalf("did not expand original line %v %d", ok, v.expanded)
	}
	editorContextClick(t, app, m, state, "output-errors")
	if len(v.rows) != 1 || v.rows[0].Level != output.Error || v.expanded != 0 {
		t.Fatal("error filter")
	}
	editorContextClick(t, app, m, state, "output-warnings")
	if len(v.rows) != 1 || v.rows[0].Level != output.Warn {
		t.Fatal("warning filter")
	}
	_, _ = p.source.Write([]byte("[WARN] RETRY now\n"))
	languageInteractionStep(t, app)
	if len(v.rows) != 2 || v.warnings != "2" {
		t.Fatal("live update lost warning filter")
	}
	m.handleBottomPanelEvent(world, "output-filter", "retry NOW")
	markPencodeRootDirtyByModel(world, m)
	languageInteractionStep(t, app)
	if len(v.rows) != 1 || v.warnings != "1" || v.errors != "0" {
		t.Fatal("text and level filters did not combine")
	}
	editorContextClick(t, app, m, state, "output-clear")
	if len(v.rows) != 0 || v.errors != "0" || v.warnings != "0" {
		t.Fatal("clear kept log rows")
	}
}

func TestOutputRowsAfterProjectSwitch(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	first := m.activeProjectState()
	m.bottom.source = m.outputStore().Channel("Extension: test")
	_, _ = m.bottom.source.Write([]byte("[WARN] first project\n"))
	editorContextClick(t, app, m, state, "status-output")
	if err := loadProjectAndWait(t, m, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	editorContextClick(t, app, m, state, "project-tab-select:"+first.Path)
	editorContextClick(t, app, m, state, "output-row-1")
	detail, ok := m.fontResources.HTMLControl(m.surface, "output-detail")
	if !ok || htmlui.ControlValue(app.World, detail) != "[WARN] first project" {
		t.Fatal("restored output row did not open its original message")
	}
}

func TestOutputLogWindow(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	p, w := &m.bottom, m.fontResources
	p.source = m.outputStore().Channel("Extension: test")
	_, _ = p.source.Write([]byte(strings.Repeat("[INFO] message\n", 1500)))
	editorContextClick(t, app, m, state, "status-output")
	languageInteractionStep(t, app)
	v := &p.logs
	area := tabScrollArea(w, m.surface, "output-list")
	scroll := w.Ref[scene.UIScroll](area)
	if scroll == nil || scroll.ContentSize.Y() < 1500*outputRowHeight || scroll.Position.Y() != scroll.ViewportSize.Y()-scroll.ContentSize.Y() || len(v.list.clicks) > outputWindow {
		t.Fatalf("initial window %d rows=%d scroll=%+v", v.first, len(v.list.clicks), scroll)
	}
	w.Mut[scene.UIScroll](area).Position[1] = -300
	languageInteractionStep(t, app)
	if v.first != 0 || !v.paused {
		t.Fatalf("scroll did not mount first rows %d", v.first)
	}
	_, _ = p.source.Write([]byte("[ERROR] late\n"))
	languageInteractionStep(t, app)
	if got := w.Ref[scene.UIScroll](area).Position.Y(); got != -300 || v.errors != "1" {
		t.Fatalf("new output interrupted reading: %g", got)
	}
	w.Mut[scene.UIScroll](area).Position[1] = 0
	languageInteractionStep(t, app)
	editorContextClick(t, app, m, state, "output-row-1")
	if v.expanded != 1 {
		t.Fatal("window lost row click handler")
	}
}
