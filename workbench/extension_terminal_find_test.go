package workbench

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

func TestExtensionTerminalFindWrappedTranscript(t *testing.T) {
	m := &workspaceModel{}
	log := extensionTerminal{find: &extensionTerminalFind{}}
	log.setSource("0123\x1b[31m故")
	log.render(m, 6, 2)
	log.setSource(log.source + "障\x1b[0m\n故\n障\n故障\nABCDEFABCDEF")
	log.render(m, 6, 2)
	log.search("故障")
	if got := log.find.matches; len(got) != 2 || log.value[got[0].Start:got[0].End] != "故\n障" || log.value[got[1].Start:got[1].End] != "故障" {
		t.Fatalf("only soft breaks should be ignored: %q, %+v", log.value, got)
	}
	log.search("abcdef")
	if got := log.find.matches; len(got) != 2 || log.value[got[0].Start:got[0].End] != "ABCDEF" || log.value[got[1].Start:got[1].End] != "ABCDEF" {
		t.Fatalf("wrong boundary offsets: %q, %+v", log.value, got)
	}
	log.search("31m")
	if log.find.label != "0/0" {
		t.Fatal("ANSI escape matched")
	}
	log.setSource("12345故障\nhello world")
	log.render(m, 6, 2)
	for _, query := range []string{"5故", "hello world"} {
		log.search(query)
		if log.find.label != "1/1" {
			t.Fatalf("wrap padding and spaces confused for %q: %q", query, log.value)
		}
	}
}

func TestExtensionPanelFindInteraction(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	w := m.fontResources
	css, err := os.ReadFile("../extensions/docker/resources/docker.css")
	if err != nil {
		t.Fatal(err)
	}
	process := &extensions.ActionSession{}
	show := func(key, source string) {
		t.Helper()
		view := peb.EditorView{
			HTML: `<section class="docker-logs" data-pencode-layout="fill"><header class="docker-log-header"><strong>Docker 日志</strong><select data-ref="log-container"><option selected>` + key + `</option></select><div class="docker-actions"><button class="docker-icon-button" data-ref="pause" type="button">II</button></div></header><div class="docker-log-body" data-ref="log-output" data-pencode-region><textarea class="docker-log-terminal" data-ref="terminal" readonly wrap="off" data-pencode-terminal-output="` + key + `">` + source + `</textarea></div></section>`,
			CSS:  string(css),
		}
		if err := m.applyExtensionUI("docker", process, peb.UI{ID: "logs", Kind: peb.Panel, View: &view}); err != nil {
			t.Fatal(err)
		}
		markPencodeRootDirtyByModel(w, m)
		for range 3 {
			languageInteractionStep(t, app)
		}
	}
	primary := input.KeyLeftControl
	if runtime.GOOS == "darwin" {
		primary = input.KeyLeftSuper
	}
	press := func(keys ...input.KeyCode) {
		t.Helper()
		for _, key := range keys {
			state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: key})
		}
		languageInteractionStep(t, app)
		for _, key := range keys {
			state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: key})
		}
		languageInteractionStep(t, app)
	}
	source := "中\x1b[31mERR\x1b[0m\n" + strings.Repeat("line\n", 70) + "中err\n" + strings.Repeat("line\n", 60)
	show("web", source)
	log := m.actions.ui.panel.terminals[0].paint
	scroll := func() float32 { return w.Ref[engineui.Textarea](log.control).ScrollY }
	tail := scroll()
	press(primary, input.KeyF)
	if log.find == nil || m.findOpen || !pencodeControlFocused(w, m.surface, "panel-find-query") {
		t.Fatalf("did not open focused panel find: editor=%v search=%+v focus=%v", m.findOpen, log.find, w.FocusedControl())
	}
	bar := editorContextBounds(t, m, "panel-find")
	logs := editorContextBounds(t, m, m.actions.ui.panel.terminals[0].id)
	right := bar.X + bar.Width
	if bar.Y < logs.Y || bar.Y > logs.Y+1 || right < logs.X+logs.Width-1 || right > logs.X+logs.Width || bar.Width != 280 {
		t.Fatalf("find bar should sit at the top right of the log viewport: bar=%+v logs=%+v", bar, logs)
	}
	state.Enqueue(input.Event{Kind: input.EventTextInput, Text: "中err"})
	for range 2 {
		languageInteractionStep(t, app)
	}
	if log.find.label != "1/2" || tail < 100 || scroll() != 0 || len(log.decorations) == 0 {
		t.Fatalf("did not reveal and highlight first match: search=%+v scroll=%v tail=%v decorations=%v", log.find, scroll(), tail, log.decorations)
	}
	press(input.KeyEnter)
	middle := scroll()
	if log.find.label != "2/2" || middle <= 0 || middle >= tail {
		t.Fatalf("second match: label=%v scroll=%v", log.find.label, middle)
	}
	show("web", source+"中err\n")
	if log.find.label != "2/3" || scroll() != middle || !pencodeControlFocused(w, m.surface, "panel-find-query") {
		t.Fatalf("refresh changed position or focus: label=%v scroll=%v", log.find.label, scroll())
	}
	if allocs := testing.AllocsPerRun(50, func() { m.syncExtensionUI(w) }); allocs != 0 {
		t.Fatalf("idle find allocated %g times", allocs)
	}
	press(input.KeyLeftShift, input.KeyEnter)
	if log.find.label != "1/3" || scroll() != 0 {
		t.Fatal("previous match did not return to first line")
	}
	press(input.KeyLeftShift, input.KeyF3)
	if log.find.label != "3/3" || scroll() <= middle {
		t.Fatal("previous did not wrap to the end")
	}
	editorContextClick(t, app, m, state, "panel-find-next")
	if log.find.label != "1/3" || scroll() != 0 {
		t.Fatal("next button did not wrap to the first match")
	}
	press(input.KeyEscape)
	if log.find != nil || m.bottom.active != pencodePanelExtension || w.FocusedControl() != log.control || scroll() != 0 {
		t.Fatalf("escape should close only search and keep the log position: find=%v active=%v focus=%v control=%v scroll=%g", log.find != nil, m.bottom.active, w.FocusedControl(), log.control, scroll())
	}
	if visible, _ := w.Get[scene.Visibility](log.decorations[0]); visible.Visible {
		t.Fatal("highlight remained after close")
	}
	w.Focus(m.editor.control)
	press(primary, input.KeyF)
	if !m.findOpen || log.find != nil {
		t.Fatal("panel intercepted editor find")
	}
	press(input.KeyEscape)
	if m.findOpen || m.bottom.active != pencodePanelExtension {
		t.Fatal("dismissing editor find closed the log panel")
	}
	w.Focus(log.control)
	field := w.Mut[engineui.TextField](log.control)
	field.Anchor, field.Caret = 0, 4
	press(primary, input.KeyF)
	if log.find == nil || log.find.query != "中ERR" || log.find.label != "1/3" {
		t.Fatal("panel find did not use the selected text")
	}
	press(input.KeyF3)
	before := scroll()
	_, retained, _ := strings.Cut(source, "\n")
	show("web", retained+"中err\n中ERR\n")
	if log.find.label != "1/3" || scroll() >= before || scroll() <= 0 {
		t.Fatalf("lost the selected log entry as the first row rolled off: %s, %v -> %v", log.find.label, before, scroll())
	}
	press(primary, input.KeyF)
	state.Enqueue(input.Event{Kind: input.EventTextInput, Text: "no such entry"})
	languageInteractionStep(t, app)
	languageInteractionStep(t, app)
	if log.find.label != "0/0" || log.find.query != "no such entry" {
		t.Fatal("reopening did not select the previous query or clear old matches")
	}
	editorContextClick(t, app, m, state, "panel-find-close")
	languageInteractionStep(t, app)
	if log.find != nil || w.FocusedControl() != log.control {
		t.Fatal("close button did not restore log focus")
	}
	press(primary, input.KeyF)
	show("worker", "different log")
	if m.panelFindTarget() != nil {
		t.Fatal("find leaked across containers")
	}
}
