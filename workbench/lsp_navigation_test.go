package workbench

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/lsp"
)

func TestLanguageDefinitionPaintsSelectionWhenOpeningFile(t *testing.T) {
	app, model, provider, state := languageInteractionFixture(t)
	world, project := model.fontResources, model.activeProjectState()
	const path, name = "Sprint.php", "updateScores"
	content := "<?php\nclass Sprint {\n" + strings.Repeat("    // comment\n", 100) +
		"    public static function " + name + "($user) {}\n}\n"
	resourceTestWrite(t, project, path, content)

	model.runLanguageAction(world, "textDocument/definition", false)
	job := languageInteractionJob(t, provider, "textDocument/definition")
	link := lsp.LocationLink{
		TargetURI: lsp.FileURI(filepath.Join(project.Path, path)),
		TargetRange: lsp.Range{
			Start: lsp.Position{Line: 102, Character: 4},
			End:   lsp.Position{Line: 102, Character: 49},
		},
		TargetSelectionRange: lsp.Range{
			Start: lsp.Position{Line: 102, Character: 27},
			End:   lsp.Position{Line: 102, Character: 39},
		},
	}
	raw, err := json.Marshal([]lsp.LocationLink{link})
	if err != nil {
		t.Fatal(err)
	}
	model.languages.events <- pencodeLanguageEvent{session: provider, method: "result", job: job, result: raw}
	languageInteractionStep(t, app)
	if err := awaitFileIO(t, model); err != nil {
		t.Fatal(err)
	}
	languageInteractionStep(t, app)

	start := strings.Index(content, name)
	field := world.Ref[engineui.TextField](model.editor.control)
	if model.activePath != path || !field.Focused || field.Caret != start || field.Anchor != start+len(name) {
		t.Fatalf("definition did not select %s: file=%q caret=%d anchor=%d focused=%v", name, model.activePath, field.Caret, field.Anchor, field.Focused)
	}
	config := state.TextInputConfig()
	if !config.Active || config.SelectionStart != start || config.SelectionEnd != start+len(name) {
		t.Fatalf("platform selection = %d:%d, active=%v, want %d:%d", config.SelectionStart, config.SelectionEnd, config.Active, start, start+len(name))
	}
	for entity, access := range world.Query[htmlui.ControlVisual]() {
		visual := access.Get()
		if visual.Control != model.editor.control || !visual.Selection {
			continue
		}
		visibility, _ := world.Get[scene.Visibility](entity)
		if visibility.Visible {
			rects, _ := world.Get[scene.UIVisualRects2D](entity)
			for _, rect := range rects {
				if rect.Width > 0 && rect.Height > 0 {
					return
				}
			}
		}
	}
	t.Fatal("the frame that opened the definition did not paint the selection")
}

func TestLanguageNavigationHighlightsEncodedRange(t *testing.T) {
	app, model, provider, _ := languageInteractionFixture(t)
	world := model.fontResources
	const content = "package demo\r\n// 😀中文 target\r\n// next 行\r\n"
	model.updateActiveContent(content)
	model.syncLanguageDocuments()
	languageInteractionStep(t, app)
	for _, encoding := range []lsp.PositionEncoding{lsp.UTF8, lsp.UTF16, lsp.UTF32} {
		for _, target := range []string{"中文", "中文 target\r\n// next 行", ""} {
			t.Run(string(encoding)+"/"+target, func(t *testing.T) {
				provider.client.Encoding = encoding
				model.languages.panel.session = provider
				start := strings.Index(content, "中文")
				end := start + len(target)
				from, err := lsp.PositionAt(content, start, encoding)
				if err != nil {
					t.Fatal(err)
				}
				to, err := lsp.PositionAt(content, end, encoding)
				if err != nil {
					t.Fatal(err)
				}
				location := lsp.Location{URI: lsp.FileURI(filepath.Join(model.projectPath, model.activePath)), Range: lsp.Range{Start: from, End: to}}
				for _, override := range []bool{false, true} {
					var selection *lsp.Range
					if override {
						r := location.Range
						selection = &r
						location.Range = lsp.Range{}
					}
					if !model.navigateLanguageLocation(world, location, selection) {
						t.Fatal("navigation was not accepted")
					}
					// A second frame catches focus or layout overwriting the selection.
					for range 2 {
						languageInteractionStep(t, app)
					}
					field := world.Ref[engineui.TextField](model.editor.control)
					wantCaret, wantAnchor := utf8.RuneCountInString(content[:start]), utf8.RuneCountInString(content[:end])
					if !field.Focused || field.Caret != wantCaret || field.Anchor != wantAnchor {
						t.Fatalf("override=%v: selected %d:%d focused=%v, want %d:%d", override, field.Caret, field.Anchor, field.Focused, wantCaret, wantAnchor)
					}
					if model.activeContent() != content {
						t.Fatal("navigation changed document content")
					}
				}
			})
		}
	}
}
