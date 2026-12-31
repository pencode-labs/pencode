package workbench

import (
	"math"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/html/css"
	"github.com/onix-engine/onix/html/parse"
	"github.com/onix-engine/onix/html/style"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/syntax"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/internal/vscodetheme"
)

func pencodeComputedTheme(t *testing.T, theme pencodeTheme, page string) map[string]*style.ComputedStyle {
	t.Helper()
	document, err := parse.Parse(page)
	if err != nil {
		t.Fatal(err)
	}
	sheet, err := css.Parse(theme.css)
	if err != nil {
		t.Fatal(err)
	}
	styles, err := style.ComputeFresh(document, sheet, style.Viewport{Width: 1440, Height: 900}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := make(map[string]*style.ComputedStyle)
	for node, computed := range styles {
		if ref, ok := node.Attr("data-ref"); ok {
			result[ref] = computed
		} else if id, ok := node.Attr("id"); ok {
			result[id] = computed
		}
	}
	return result
}

func TestPencodeWorkbenchThemeColors(t *testing.T) {
	source, err := os.ReadFile("../resources/workbench/assets/ui/pencode.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range pencodeThemeIDs {
		t.Run(id, func(t *testing.T) {
			theme, err := pencodeBuiltinTheme(id)
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := preparePencodeTheme(id, theme, string(source))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(prepared.css, "var(") {
				t.Fatal("unresolved theme color")
			}
			tabs := pencodeComputedTheme(t, prepared, `<div class="pencode-tabs" id="strip">
				<div class="pencode-tab" id="idle"><button class="pencode-tab-close"><img id="idle-close"></button></div>
				<div class="pencode-tab active" id="selected"><button class="pencode-tab-close"><img id="selected-close"></button></div>
			</div>`)
			selected := tabs["selected"]
			if selected.BorderRadius.TopLeft.Horizontal != style.LengthPx(6) || selected.BackgroundColor == tabs["strip"].BackgroundColor ||
				selected.BackgroundColor.Color.A == 0 || tabs["idle"].BackgroundColor.Color.A != 0 {
				t.Fatal("only the selected tab should have a distinct rounded background")
			}
			if tabs["idle-close"].Opacity.Number != 0 || tabs["selected-close"].Opacity.Number == 0 {
				t.Fatal("only the selected tab should show a close icon at rest")
			}
			if strings.Contains(prepared.resolveCSS("var(--vscode-tab-border) var(--vscode-tab-activeBorder) var(--vscode-tab-inactiveBackground)"), "var(") {
				t.Fatal("extension tab colors were left unresolved")
			}
			completionColors := make(map[string]int)
			for _, kind := range []int{3, 7, 8, 14, 21} {
				icon := languageCompletionIcon(kind)
				_, color, ok := strings.Cut(prepared.icons[icon], "?foreground=")
				if !ok || color == "" {
					t.Fatalf("completion kind %d has no theme color", kind)
				}
				if previous, exists := completionColors[color]; exists {
					t.Fatalf("completion kinds %d and %d use the same color", previous, kind)
				}
				completionColors[color] = kind
			}
			for severity, color := range prepared.diagnosticColors {
				if color.A == 0 {
					t.Fatalf("severity %d has no diagnostic color", severity)
				}
				for previous := 1; previous < severity; previous++ {
					if color == prepared.diagnosticColors[previous] {
						t.Fatalf("severities %d and %d use the same color", previous, severity)
					}
				}
			}
			inline := pencodeComputedTheme(t, prepared, `<div class="sc-inline-change added" data-ref="added"></div><div class="sc-inline-change deleted" data-ref="deleted"></div>`)
			for _, kind := range []string{"added", "deleted"} {
				if value := inline[kind]; value == nil || value.BackgroundColor.Color.A == 0 {
					t.Fatalf("%s inline difference has no background", kind)
				}
			}
			sourcePanel := pencodeComputedTheme(t, prepared, `<section class="sc-panel">
				<div id="sc-repositories-resize" class="pencode-sidebar-resize resizing" data-ref="repositories-divider"></div>
				<aside class="sc-changes" data-ref="changes"></aside>
				<div id="sc-changes-resize" class="pencode-sidebar-resize resizing" data-ref="changes-divider"></div>
			</section>`)
			for _, ref := range []string{"repositories-divider", "changes-divider"} {
				divider := sourcePanel[ref]
				if got, want := divider.BackgroundColor.Color, sourcePanel["changes"].BackgroundColor.Color; got != want || want.A == 0 {
					t.Fatalf("%s background = %v, changes pane = %v", ref, got, want)
				}
				if divider.BorderWidth.Left != style.LengthPx(1) || divider.BorderColor.Left.Color != style.Color(*theme.Colors.FocusBorder) {
					t.Fatalf("%s is missing the theme's 1px drag indicator", ref)
				}
			}
			connections := pencodeComputedTheme(t, prepared, `<div class="pencode-connection-feedback error" data-ref="error"></div><div class="pencode-connection-row connected" data-ref="connected"></div><span class="pencode-connection-dot connected" data-ref="connected-base"></span>`)
			for _, test := range []struct {
				ref                string
				background, border float64
			}{
				{"error", .08, .4},
				{"connected", .08, 0},
			} {
				computed := connections[test.ref]
				if computed == nil {
					t.Fatalf("missing connection %s", test.ref)
				}
				base := computed.Color.Color
				if test.ref == "connected" {
					base = connections["connected-base"].BackgroundColor.Color
				}
				want := base
				want.A = uint8(math.Round(float64(base.A) * test.background))
				if computed.BackgroundColor.Color != want {
					t.Fatalf("%s mixed theme background = %+v, want %+v", test.ref, computed.BackgroundColor.Color, want)
				}
				if test.border != 0 {
					want.A = uint8(math.Round(float64(base.A) * test.border))
					if computed.BorderColor.Top.Color != want {
						t.Fatalf("mixed error border = %+v, want %+v", computed.BorderColor.Top.Color, want)
					}
				}
			}

			link := pencodeComputedTheme(t, prepared, `<div class="pencode-lsp-hover-underline"><span data-ref="link"></span></div>`)["link"]
			if link == nil || prepared.link != pencodeSyntaxColor(syntax.Color(link.BackgroundColor.Color)) {
				t.Fatal("Ctrl hover text and underline use different theme colors")
			}
			choices := pencodeComputedTheme(t, prepared, `<label class="pencode-storage-choice"><input type="checkbox" data-ref="checked" checked><input type="checkbox" data-ref="disabled" disabled></label>`)
			if checked := choices["checked"]; checked.BackgroundColor.Color != style.Color(*theme.Colors.ButtonBackground) ||
				checked.Color.Color != style.Color(*theme.Colors.ButtonForeground) || checked.Appearance == style.Keyword("none") {
				t.Fatal("selected storage checkbox did not use the theme's button colors and native checkmark")
			}
			if disabled := choices["disabled"]; disabled.BackgroundColor.Color != style.Color(*theme.Colors.SettingsDropdownBackground) ||
				disabled.Opacity.Number <= 0 || disabled.Opacity.Number >= 1 {
				t.Fatal("disabled storage checkbox did not use the dimmed theme background")
			}
			for _, pageName := range []string{"launcher.html", "workspace.html"} {
				page, err := os.ReadFile("../resources/workbench/assets/ui/" + pageName)
				if err != nil {
					t.Fatal(err)
				}
				computed := pencodeComputedTheme(t, prepared, string(page))
				pairs := []struct{ ref, key string }{
					{"settings-panel", "editorWidget.background"}, {"theme-select", "settings.dropdownBackground"},
					{"storage-large", "settings.dropdownBackground"},
					{"quick-open", "quickInput.background"},
				}
				if pageName == "workspace.html" {
					if computed["file-tree"] != nil {
						t.Fatal("unexpected title bar sidebar button")
					}
					frame := computed["root"].BackgroundColor.Color
					editor := style.Color(theme.EditorBackground())
					if frame.A == 0 || frame == editor || frame.R > editor.R || frame.G > editor.G || frame.B > editor.B {
						t.Fatalf("workspace background %v should be darker than editor %v", frame, editor)
					}
					for _, ref := range []string{"sidebar", "editor-panel", "bottom-panel"} {
						panel := computed[ref]
						if panel.BackgroundColor.Color != editor || panel.BorderWidth.Top != style.LengthPx(0) || panel.BorderWidth.Left != style.LengthPx(0) {
							t.Fatalf("%s should use the editor background without a frame", ref)
						}
					}
					for _, ref := range []string{"file-context-delete", "file-context-delete-shortcut"} {
						if computed[ref].Color.Color != style.Color(*theme.Colors.ErrorForeground) {
							t.Fatalf("%s did not use the theme's error foreground", ref)
						}
					}
					completion := computed["lsp-completion-list"]
					if completion == nil || completion.ScrollbarWidth != style.Keyword("thin") || completion.ScrollbarThumbColor != style.ColorValue(style.Color(*theme.Colors.ScrollbarSliderBackground)) || completion.ScrollbarTrackColor != style.ColorValue(style.Color{}) {
						t.Fatal("completion scrollbar did not follow the workbench theme")
					}
					pairs = append(pairs, struct{ ref, key string }{"tabs", "editor.background"}, struct{ ref, key string }{"find-bar", "editorWidget.background"})
					for _, ref := range []string{"workspace", "project-tree", "activity-bar", "code-graph"} {
						if node := computed[ref]; node == nil || node.BackgroundColor.Color.A != 0 {
							t.Fatalf("%s should have a transparent background", ref)
						}
					}
				} else {
					pairs = append(pairs, struct{ ref, key string }{"root", "editor.background"})
				}
				for _, pair := range pairs {
					value := computed[pair.ref]
					if value == nil {
						t.Fatalf("%s is missing %s", pageName, pair.ref)
					}
					want, ok := vscodetheme.LookupColor(&theme.Colors, pair.key)
					if !ok || value.BackgroundColor.Color != style.Color(want) {
						t.Fatalf("%s %s background = %v, want %v", pageName, pair.ref, value.BackgroundColor.Color, want)
					}
				}
				if titlebar := computed["titlebar"]; titlebar == nil || titlebar.BackgroundColor.Color.A != 0 {
					t.Fatal("titlebar should have a transparent background")
				}
				if computed["theme-select"].Color.Color != style.Color(*theme.Colors.SettingsDropdownForeground) {
					t.Fatal("theme selector foreground did not follow the theme")
				}
			}
		})
	}
}

func TestPencodeCustomWorkbenchThemeAndLightDefaults(t *testing.T) {
	source, err := os.ReadFile("../resources/workbench/assets/ui/pencode.css")
	if err != nil {
		t.Fatal(err)
	}
	theme, err := vscodetheme.Load(fstest.MapFS{"resources/custom.json": &fstest.MapFile{Data: []byte(`{
  "type":"light",
  "colors":{
   "titleBar.activeBackground":"#112233", "sideBar.background":"#ddeeff",
   "tab.activeBackground":"#fedcba", "tab.activeBorder":"#654321",
   "statusBar.background":"#abcdef", "statusBar.foreground":"#123456",
   "input.background":"#eeddcc", "dropdown.background":"#ffeedd",
   "widget.shadow":"#00000000", "icon.foreground":"#2468ac",
   "window.activeBorder":"#135790", "editorRuler.foreground":"#456789",
   "editorBracketMatch.background":"#34567890",
   "scmGraph.foreground2":"#8c36b0", "symbolIcon.functionForeground":"#bc246880",
   "gitDecoration.ignoredResourceForeground":"#789abc"
  }
 }`)}}, "resources/custom.json")
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := preparePencodeTheme("custom", theme, string(source))
	if err != nil {
		t.Fatal(err)
	}
	fixture := `<div data-ref="root" class="pencode-root">
  <header data-ref="titlebar" class="pencode-titlebar"></header>
  <nav data-ref="projects" class="pencode-explorer"></nav>
  <div data-ref="tab" class="pencode-tab active"><button data-ref="tab-label" class="pencode-tab-select">main.go</button></div>
  <footer data-ref="status" class="pencode-statusbar">Ready</footer>
  <section data-ref="find" class="pencode-find"><input data-ref="query"></section>
  <select data-ref="theme-select" class="pencode-settings-select"></select>
  <span data-ref="graph-main" class="sc-graph-color-0"></span>
  <span data-ref="graph-branch" class="sc-graph-color-1"></span>
  <button class="pencode-tree-row directory"><span data-ref="ignored-directory" class="pencode-tree-name" data-file-decoration="ignored">cache</span></button>
  <button class="pencode-tree-row active"><span data-ref="ignored-active" class="pencode-tree-name" data-file-decoration="ignored">debug.log</span></button>
 </div>`
	computed := pencodeComputedTheme(t, prepared, fixture)
	for _, ref := range []string{"ignored-directory", "ignored-active"} {
		if computed[ref].Color.Color != (style.Color{R: 0x78, G: 0x9a, B: 0xbc, A: 255}) {
			t.Fatalf("%s did not use the custom Git ignore color", ref)
		}
	}
	if computed["graph-main"].Color.Color != (style.Color{G: 109, B: 190, A: 255}) || computed["graph-branch"].Color.Color != (style.Color{R: 140, G: 54, B: 176, A: 255}) {
		t.Fatal("graph colors lost the light palette or custom theme override")
	}
	for ref, expected := range map[string]style.Color{
		"root": {R: 255, G: 255, B: 255, A: 255}, "titlebar": {},
		"projects": {}, "tab": {R: 0xfe, G: 0xdc, B: 0xba, A: 255},
		"status": {}, "query": {R: 0xee, G: 0xdd, B: 0xcc, A: 255},
		"theme-select": {R: 0xff, G: 0xee, B: 0xdd, A: 255},
	} {
		if computed[ref].BackgroundColor.Color != expected {
			t.Fatalf("custom %s background = %v, want %v", ref, computed[ref].BackgroundColor.Color, expected)
		}
	}
	if computed["tab-label"].Color.Color != (style.Color{R: 0x33, G: 0x33, B: 0x33, A: 255}) || theme.EditorForeground() != (syntax.Color{A: 255}) {
		t.Fatal("light theme did not default to dark editor text")
	}
	if computed["status"].Color.Color != style.Color(theme.EditorForeground()) {
		t.Fatal("status bar foreground should follow the editor theme")
	}
	if computed["find"].BoxShadow[0].Color.A != 0 {
		t.Fatal("custom transparent shadow was lost")
	}
	if prepared.border != graphics.ColorFromRGB(0x13, 0x57, 0x90) || prepared.guide != graphics.ColorFromRGB(0x45, 0x67, 0x89) || !strings.HasSuffix(prepared.icons[pencodeIconKey{"icons/close.svg", "icon.foreground"}], "foreground=2468ac") {
		t.Fatal("native decorations or icon palette did not adopt custom colors")
	}
	if prepared.bracketBackground != graphics.ColorFromRGBA(0x34, 0x56, 0x78, 0x90) {
		t.Fatal("matching brackets did not use the custom background")
	}
	if source := prepared.icons[languageCompletionIcon(3)]; source != "icons/square-function.svg?foreground=bc246880" {
		t.Fatalf("completion icon did not adopt custom color and opacity: %s", source)
	}
}

func TestPencodeWorkbenchDiagnosticThemeOverrides(t *testing.T) {
	theme, err := vscodetheme.Load(fstest.MapFS{"diagnostics.json": &fstest.MapFile{Data: []byte(`{
  "type":"light", "colors":{
   "editorError.foreground":"#cc1122", "editorWarning.foreground":"#bb990080",
   "editorInfo.foreground":"#1177cc", "editorHint.foreground":"#77777700"
  }
 }`)}}, "diagnostics.json")
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := preparePencodeTheme("diagnostics", theme, "")
	if err != nil {
		t.Fatal(err)
	}
	for severity, key := range [...]string{"editorInfo.foreground", "editorError.foreground", "editorWarning.foreground", "editorInfo.foreground", "editorHint.foreground"} {
		want, ok := theme.Colors.CustomColor(key)
		if !ok || prepared.diagnosticColors[severity] != pencodeSyntaxColor(want) {
			t.Fatalf("severity %d ignored theme color %s", severity, key)
		}
	}
}

func TestPencodeWorkbenchThemeSyncReusesCache(t *testing.T) {
	app, session := newPencodeTestApp(t)
	model := session.active.model
	content := model.fontResources
	editor := model.editor.control
	field := content.Mut[engineui.TextField](editor)
	field.Caret, field.Anchor = 18, 8
	model.selectTheme("light-plus")
	markPencodeRootDirtyByModel(content, model)
	if _, err := app.Step(); err != nil {
		t.Fatal(err)
	}
	surface, _ := content.Get[htmlui.Surface](model.surface)
	border, _ := content.Get[scene.UIShape2D[scene.UIBorder]](model.windowBorder)
	guide, _ := content.Get[scene.Sprite2D](model.editor.guide)
	if surface.CSS != model.workbenchTheme.css || border.Shape.Border != model.workbenchTheme.border || guide.Shape.Fill != model.workbenchTheme.guide || editor != model.editor.control {
		t.Fatal("theme switch left stale workbench styles or replaced the editor")
	}
	field = content.Mut[engineui.TextField](editor)
	nativeStyle, ok := content.Get[engineui.StyleOverride[engineui.TextFieldStyle]](editor)
	if field.Caret != 18 || field.Anchor != 8 || !ok || nativeStyle.Value.Caret.Background.Fill != graphics.Black || nativeStyle.Value.Selection.Background.Fill != pencodeSyntaxColor(*model.syntaxTheme.Colors.EditorSelectionBackground) {
		t.Fatalf("theme switch: caret=%d anchor=%d style=%v caretColor=%+v selectionColor=%+v", field.Caret, field.Anchor, ok, nativeStyle.Value.Caret.Background.Fill, nativeStyle.Value.Selection.Background.Fill)
	}
	if got := nativeStyle.Value.Body.Normal.Background.Fill; got != pencodeSyntaxColor(model.syntaxTheme.EditorBackground()) {
		t.Fatalf("theme switch left the editor background at %+v", got)
	}
	version := app.World.MutationVersion()
	model.workbenchTheme.editorColors.apply(content, editor)
	if app.World.MutationVersion() != version {
		t.Fatal("unchanged editor colors marked the style as changed")
	}
	var treeIconFound bool
	for _, access := range content.Query[htmlui.Component[treeProps, treeRowState]]() {
		component := access.Ref()
		if component.Props.Theme != model.workbenchTheme {
			t.Fatal("directory row retained the previous theme")
		}
		treeIconFound = true
	}
	if !treeIconFound {
		t.Fatal("fixture has no directory row")
	}
	for _, access := range content.Query[htmlui.Component[tabProps, struct{}]]() {
		if access.Ref().Props.Theme != model.workbenchTheme {
			t.Fatal("tab retained the previous theme")
		}
	}
	if allocations := testing.AllocsPerRun(100, func() {
		model.syncWorkbenchTheme(content)
		model.workbenchTheme.editorColors.apply(content, editor)
		model.themedIcon("icons/close.svg", "icon.foreground")
		model.selectTheme("light-plus")
	}); allocations != 0 {
		t.Fatalf("unchanged theme allocated %g times", allocations)
	}
}

func TestPencodeIconOnlyThemeChangeUpdatesTexture(t *testing.T) {
	app, session := newPencodeTestApp(t)
	model, provider := session.active.model, session.active.icons
	original, ok := provider.ResolveHTMLImage(model.themedIcon("icons/settings.svg", "icon.foreground"), 0, 0)
	if !ok {
		t.Fatal("settings icon was not decoded")
	}
	theme := *model.syntaxTheme
	theme.Colors.IconForeground = &syntax.Color{R: 255, A: 255}
	prepared, err := preparePencodeTheme("red-icons", &theme, model.themeSourceCSS)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.css != model.workbenchTheme.css {
		t.Fatal("fixture changed more than icon colors")
	}
	model.themes = append(model.themes, prepared)
	model.selectTheme("red-icons")
	markPencodeRootDirtyByModel(model.fontResources, model)
	if _, err := app.Step(); err != nil {
		t.Fatal(err)
	}
	changed, ok := provider.ResolveHTMLImage(model.themedIcon("icons/settings.svg", "icon.foreground"), 0, 0)
	if !ok || changed == original {
		t.Fatal("icon color reused the previous texture")
	}
	var found bool
	for _, access := range model.fontResources.Query[scene.Sprite2D]() {
		if access.Ref().Texture == original {
			t.Fatal("rendered icon retained its old texture")
		}
		found = found || access.Ref().Texture == changed
	}
	if !found {
		t.Fatal("new icon texture was not rendered")
	}
}

func TestPencodeSettingsIndicatorsAndOptionsFollowThemes(t *testing.T) {
	app, session := newPencodeTestApp(t)
	model := session.active.model
	model.settingsOpen = true
	for _, id := range []string{"light-plus", "dark-plus", "monokai"} {
		model.selectTheme(id)
		markPencodeRootDirtyByModel(model.fontResources, model)
		if _, err := app.Step(); err != nil {
			t.Fatal(err)
		}
		found := 0
		for entity, access := range model.fontResources.Query[scene.UIImage2D]() {
			parent, ok := model.fontResources.Get[scene.Parent](entity)
			if !ok {
				continue
			}
			control, ok := model.fontResources.Get[htmlui.Control](parent.Entity)
			if !ok || control.Tag != "select" {
				continue
			}
			image := access.Ref()
			want := pencodeSyntaxColor(*model.syntaxTheme.Colors.SettingsDropdownForeground)
			if image.Tint != want {
				t.Fatalf("%s selector %s indicator tint = %v, want %v", id, control.ID, image.Tint, want)
			}
			found++
		}
		if found == 0 {
			t.Fatal("no rendered settings indicators")
		}
		palette, ok := model.fontResources.Get[engineui.HTMLSelectStyle](model.surface)
		if !ok {
			t.Fatal("HTML surface has no themed option palette")
		}
		for _, state := range []engineui.ControlState{{Selected: true}, {Hovered: true}, {Pressed: true}} {
			background := palette.Item.Resolve(state).Background.Fill
			foreground := palette.Text.Resolve(state)
			if background != pencodeSyntaxColor(*model.syntaxTheme.Colors.ListActiveSelectionBackground) || foreground != pencodeSyntaxColor(*model.syntaxTheme.Colors.ListActiveSelectionForeground) {
				t.Fatalf("%s option state %+v has stale theme colors: %v, %v", id, state, background, foreground)
			}
		}
	}
}
