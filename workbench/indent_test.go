package workbench

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/onix-engine/onix/input"
	engineui "github.com/onix-engine/onix/ui"
)

func TestPHPBlockIndentWithSyntax(t *testing.T) {
	const source = "<?php\nclass Activity\n{\n    public static function isLimitActivity(): bool\n    {\n        // {\n        return true;\n    }\n}"
	file := &openFile{Path: "Activity.php", contentSnapshot: snapshotText(source)}
	m := workspaceModel{activePath: file.Path, files: map[string]*openFile{file.Path: file}}
	defer m.closeHighlightWorker()
	m.ensureSyntaxTheme()
	settlePencodeHighlight(t, &m)
	buffer := file.snapshotBuffer()
	for _, tc := range []struct{ prefix, want string }{
		{"bool\n    {", "\n        "},
		{"// {", "\n        "},
	} {
		caret := strings.Index(source, tc.prefix) + len(tc.prefix)
		if got, _, _ := m.editor.lineBreak(editorIndentLanguage(file.Path), buffer, caret, caret); got != tc.want {
			t.Errorf("Enter after %q inserted %q, want %q", tc.prefix, got, tc.want)
		}
	}
}

func TestVSCodeEnterLanguageRules(t *testing.T) {
	for _, tc := range []struct {
		path, before, after, text string
		tail, skipped             int
	}{
		{"test.php", "    $arr = [", "];", "\n        \n    ", 5, 0},
		{"test.php", "    run(", ")", "\n        \n    ", 5, 0},
		{"test.php", "    if ($ok):", "", "\n        ", 0, 0},
		{"test.php", "    if ($ok):run();", "  endif;", "\n", 0, 2},
		{"test.php", "    if ($ok)\n        run();", "", "\n    ", 0, 0},
		{"test.php", "    /**", " */", "\n     * \n    ", 5, 0},
		{"test.php", "     * 中文", "", "\n     * ", 0, 0},
		{"test.php", "     */", "", "\n    ", 0, 0},
		{"test.php", "    // 中文", " del texto", "\n    // ", 0, 0},
		{"test.py", "    if active:", "", "\n        ", 0, 0},
		{"test.py", "        return 0", "", "\n        ", 0, 0},
		{"test.html", "<div>", "</div>", "\n    \n", 1, 0},
	} {
		t.Run(tc.path+"/"+tc.before, func(t *testing.T) {
			var editor pencodeEditor
			var buffer input.TextBuffer
			buffer.SyncSnapshot(snapshotText(tc.before + tc.after))
			start := utf8.RuneCountInString(tc.before)
			text, end, tail := editor.lineBreak(editorIndentLanguage(tc.path), &buffer, start, start)
			if text != tc.text || end != start+tc.skipped || tail != tc.tail {
				t.Fatalf("inserted %q, replace end %d, bytes after caret %d", text, end, tail)
			}
		})
	}
}

func TestVSCodeEnterPatternsCompile(t *testing.T) {
	catalog := editorIndentLanguages()
	for _, matches := range []map[string]func() *editorLanguageIndent{catalog.names, catalog.extensions} {
		for _, load := range matches {
			load()
		}
	}
}

func TestEditorEnterKeepsIndent(t *testing.T) {
	app, session := newPencodeTestApp(t)
	m := session.active.model
	world := m.fontResources
	world.Focus(m.editor.control)
	state, _ := app.World.GetResource[*input.State]()
	enter := input.Event{Kind: input.EventTextCommand, Command: input.TextCommandEnter}
	for _, tc := range []struct {
		name, before, selected, after, inserted string
		events                                  []input.Event
	}{
		{"end of statement", "<?php\n        $thresholds = [];", "", "\n        foreach", "\n        ", []input.Event{{Kind: input.EventKeyDown, Key: input.KeyEnter}, {Kind: input.EventKeyUp, Key: input.KeyEnter}}},
		{"PHP block before return", "    public static function isLimitActivity(): bool\n    {", "", "\n        return true;\n    }", "\n        ", []input.Event{enter}},
		{"existing two-space body", "  if (ok) {", "", "\n    run();\n  }", "\n    ", []input.Event{enter}},
		{"new nested block", "    if (ok) {  ", "", "", "\n        ", []input.Event{enter}},
		{"tab-indented block", "\tif (ok) {", "", "\n\t}", "\n\t\t", []input.Event{enter}},
		{"ordinary line after a block", "\tif (ok) {}", "", "", "\n\t", []input.Event{enter}},
		{"mixed indent and selection", "中文\n\t  $变量", " = 2;\n    ", "next", "\n\t  ", []input.Event{enter}},
		{"inside indent", "  ", "  ", "code", "\n  ", []input.Event{enter}},
		{"blank line and queued typing", "\t", "", "", "\n\t\n\t字", []input.Event{enter, enter, {Kind: input.EventTextInput, Text: "字"}}},
		{"no indent", "code", "", "", "\n", []input.Event{enter}},
		{"literal newline", "    code", "", "", "\n", []input.Event{{Kind: input.EventTextInput, Text: "\n"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := tc.before + tc.selected + tc.after
			m.updateActiveContent(value)
			start := utf8.RuneCountInString(tc.before)
			m.setEditorSnapshotAndCaret(world, m.activeSnapshot(), start)
			world.Mut[engineui.TextField](m.editor.control).Anchor = start + utf8.RuneCountInString(tc.selected)
			for _, event := range tc.events {
				state.Enqueue(event)
			}
			languageInteractionStep(t, app)
			want := tc.before + tc.inserted + tc.after
			field, _ := world.Get[engineui.TextField](m.editor.control)
			if m.activeContent() != want || field.Caret != start+utf8.RuneCountInString(tc.inserted) || field.Anchor != field.Caret {
				t.Fatalf("content %q, selection %d..%d", m.activeContent(), field.Anchor, field.Caret)
			}
			if !m.undoActiveContent(world) || m.activeContent() != value {
				t.Fatalf("undo produced %q", m.activeContent())
			}
		})
	}

	t.Run("paired brackets restore the caret on redo", func(t *testing.T) {
		const before = "    values := ["
		const original = before + "]"
		const want = before + "\n        \n    ]"
		const caret = len(before) + len("\n        ")
		m.updateActiveContent(original)
		m.setEditorSnapshotAndCaret(world, m.activeSnapshot(), len(before))
		state.Enqueue(enter)
		languageInteractionStep(t, app)
		check := func() {
			t.Helper()
			field, _ := world.Get[engineui.TextField](m.editor.control)
			if m.activeContent() != want || field.Caret != caret || field.Anchor != caret {
				t.Fatalf("content %q, selection %d..%d", m.activeContent(), field.Anchor, field.Caret)
			}
		}
		check()
		if !m.undoActiveContent(world) || m.activeContent() != original || !m.redoActiveContent(world) {
			t.Fatal("could not undo and redo the paired line break")
		}
		check()
	})
}
