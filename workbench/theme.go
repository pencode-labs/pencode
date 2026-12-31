package workbench

import (
	"fmt"
	"strings"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/syntax"
	engineui "github.com/onix-engine/onix/ui"
	"github.com/pencode-labs/pencode/internal/vscodetheme"
)

type pencodeTheme struct {
	selectStyle       engineui.HTMLSelectStyle
	theme             *syntax.Theme
	variables         map[string]string
	icons             map[pencodeIconKey]string
	label             string
	css               string
	id                string
	editorColors      pencodeTextFieldColors
	diagnosticColors  [len(pencodeProblemSeverities)]graphics.ColorRGBA
	findColors        [3]graphics.ColorRGBA
	matchBackground   graphics.ColorRGBA
	matchBorder       graphics.ColorRGBA
	border, guide     graphics.ColorRGBA
	bracket, link     graphics.ColorRGBA
	bracketBackground graphics.ColorRGBA
	gitAnnotation     [sourceGraphColorCount + 1]graphics.ColorRGBA
	unusedOpacity     float32
}

type pencodeTextFieldColors struct {
	background, caret, selection graphics.ColorRGBA
}

func (colors pencodeTextFieldColors) apply(world *module.Content, control ecs.Entity) {
	current := world.Ref[engineui.StyleOverride[engineui.TextFieldStyle]](control)
	if current != nil && current.Value.Body.Normal.Background.Fill == colors.background &&
		current.Value.Caret.Background.Fill == colors.caret && current.Value.Selection.Background.Fill == colors.selection {
		return
	}
	_ = world.Insert(control, engineui.StyleOverride[engineui.TextFieldStyle]{Value: engineui.TextFieldStyle{
		Body:      engineui.NewStateStyle(engineui.ColorSurface(colors.background)),
		Caret:     engineui.ColorSurface(colors.caret),
		Selection: engineui.ColorSurface(colors.selection),
	}})
}

type pencodeIconKey struct{ source, foreground string }

var pencodeThemeIcons = [...]struct{ ref, source, foreground string }{
	{"add-project-icon", "icons/add.svg", "icon.foreground"},
	{"connection-open-icon", "icons/remote.svg", "icon.foreground"},
	{"open-marketplace-icon", "icons/extensions.svg", "icon.foreground"},
	{"market-title-icon", "icons/extensions.svg", "textLink.foreground"},
	{"market-search-icon", "icons/search.svg", "descriptionForeground"},
	{"market-refresh-icon", "icons/refresh-cw.svg", "icon.foreground"},
	{"market-install-icon", "icons/arrow-up.svg", "button.foreground"},
	{"market-more-icon", "icons/ellipsis.svg", "icon.foreground"},
	{"market-menu-folder-icon", "icons/folder.svg", "icon.foreground"},
	{"market-trash-icon", "icons/trash.svg", "errorForeground"},
	{"market-folder-icon", "icons/folder.svg", "descriptionForeground"},
	{"market-open-icon", "icons/arrow-right.svg", "textLink.foreground"},
	{"close-marketplace-icon", "icons/close.svg", "icon.foreground"},
	{"open-settings-icon", "icons/settings.svg", "icon.foreground"},
	{"window-minimize-icon", "icons/minimize.svg", "icon.foreground"},
	{"window-maximize-icon", "icons/maximize.svg", "icon.foreground"},
	{"window-close-icon", "icons/close.svg", "icon.foreground"},
	{"close-settings-icon", "icons/close.svg", "icon.foreground"},
	{"keymap-create-icon", "icons/copy.svg", "icon.foreground"},
	{"keymap-rename-icon", "icons/edit.svg", "icon.foreground"},
	{"keymap-delete-icon", "icons/trash.svg", "errorForeground"},
	{"settings-extensions-toggle", "icons/chevron-right.svg", "icon.foreground"},
	{"open-project-icon", "icons/folder-opened.svg", "textLink.foreground"},
	{"launcher-connect-icon", "icons/remote.svg", "icon.foreground"},
	{"launcher-window-icon", "icons/add.svg", "icon.foreground"},
	{"launcher-extensions-icon", "icons/extensions.svg", "icon.foreground"},
	{"launcher-settings-icon", "icons/settings.svg", "icon.foreground"},
	{"recent-search-icon", "icons/search.svg", "icon.foreground"},
	{"recent-cancel-icon", "icons/close.svg", "icon.foreground"},
	{"statusbar-grip-icon", "icons/gripper.svg", "icon.foreground"},
	{"sidebar-grip-icon", "icons/gripper.svg", "icon.foreground"},
	{"editor-grip-icon", "icons/gripper.svg", "icon.foreground"},
	{"panel-grip-icon", "icons/gripper.svg", "icon.foreground"},
	{"dock-reset-icon", "icons/discard.svg", "icon.foreground"},
	{"collapse-directories-icon", "icons/list-collapse.svg", "icon.foreground"},
	{"reveal-active-file-icon", "icons/locate-fixed.svg", "icon.foreground"},
	{"reload-from-disk-icon", "icons/refresh-cw.svg", "icon.foreground"},
	{"find-previous-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"find-heading-icon", "icons/search.svg", "textLink.foreground"},
	{"find-toggle-replace-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"folder-search-heading-icon", "icons/search.svg", "textLink.foreground"},
	{"folder-search-project-icon", "icons/folder.svg", "descriptionForeground"},
	{"folder-search-toggle-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"folder-search-close-icon", "icons/close.svg", "icon.foreground"},
	{"folder-search-previous-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"folder-search-next-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"find-next-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"find-close-icon", "icons/close.svg", "icon.foreground"},
	{"panel-find-previous-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"panel-find-next-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"panel-find-close-icon", "icons/close.svg", "icon.foreground"},
	{"output-clear-icon", "icons/clear-all.svg", "icon.foreground"},
	{"output-error-icon", "icons/error.svg", "problemsErrorIcon.foreground"},
	{"output-warning-icon", "icons/warning.svg", "problemsWarningIcon.foreground"},
	{"output-search-icon", "icons/search.svg", "descriptionForeground"},
	{"output-wrap-icon", "icons/word-wrap.svg", "icon.foreground"},
	{"output-raw-icon", "icons/file-text.svg", "icon.foreground"},
	{"debug-clear-icon", "icons/clear-all.svg", "icon.foreground"},
	{"terminal-new-icon", "icons/add.svg", "icon.foreground"},
	{"panel-close-icon", "icons/close.svg", "icon.foreground"},
	{"lsp-close-icon", "icons/close.svg", "icon.foreground"},
	{"lsp-previous-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"lsp-next-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"lsp-completion-previous-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"lsp-completion-next-icon", "icons/chevron-right.svg", "icon.foreground"},
	{"debug-add-icon", "icons/add.svg", "button.foreground"},
	{"debug-launch-icon", "icons/debug-launch.svg", "descriptionForeground"},
	{"debug-prompt-icon", "icons/chevron-right.svg", "textLink.foreground"},
	{"debug-evaluate-icon", "icons/enter.svg", "icon.foreground"},
	{"debug-reload-icon", "icons/refresh-cw.svg", "icon.foreground"},
	{"debug-start-icon", "icons/debug-start.svg", "debugIcon.startForeground"},
	{"debug-continue-icon", "icons/debug-continue.svg", "debugIcon.startForeground"},
	{"debug-next-icon", "icons/debug-step-over.svg", "icon.foreground"},
	{"debug-stepIn-icon", "icons/debug-step-into.svg", "icon.foreground"},
	{"debug-stepOut-icon", "icons/debug-step-out.svg", "icon.foreground"},
	{"debug-stop-icon", "icons/debug-stop.svg", "debugIcon.stopForeground"},
}

// Unspecified editor decorations inherit the theme's default token foreground.
func themeForeground(theme *syntax.Theme, color *syntax.Color) syntax.Color {
	if color != nil {
		return *color
	}
	if theme.BaseForeground != nil {
		return *theme.BaseForeground
	}
	return theme.EditorForeground()
}

// Missing component colors inherit their parent surface before using the
// built-in light/dark palette. Explicit transparent colors remain transparent.
var pencodeColorParents = map[string]string{
	"notifications.background":            "editorWidget.background",
	"notifications.foreground":            "editorWidget.foreground",
	"notifications.border":                "widget.border",
	"notificationsInfoIcon.foreground":    "editorInfo.foreground",
	"notificationsWarningIcon.foreground": "editorWarning.foreground",
	"notificationsErrorIcon.foreground":   "editorError.foreground",
	"titleBar.activeForeground":           "foreground",
	"activityBar.background":              "sideBar.background",
	"activityBar.foreground":              "icon.foreground",
	"activityBar.inactiveForeground":      "descriptionForeground",
	"sideBar.foreground":                  "foreground",
	"sideBarSectionHeader.foreground":     "sideBar.foreground",
	"sideBarSectionHeader.background":     "sideBar.background",
	"tab.activeBackground":                "editor.background",
	"tab.activeForeground":                "editor.foreground",
	"tab.hoverForeground":                 "tab.activeForeground",
	"editorWidget.foreground":             "foreground",
	"editorWidget.border":                 "widget.border",
	"quickInput.background":               "editorWidget.background",
	"quickInput.foreground":               "foreground",
	"settings.headerForeground":           "foreground",
	"settings.dropdownBackground":         "dropdown.background",
	"settings.dropdownForeground":         "dropdown.foreground",
	"settings.dropdownBorder":             "dropdown.border",
	"icon.foreground":                     "foreground",
	"symbolIcon.textForeground":           "icon.foreground",
	"symbolIcon.snippetForeground":        "icon.foreground",
	"symbolIcon.colorForeground":          "icon.foreground",
	"symbolIcon.fileForeground":           "icon.foreground",
	"symbolIcon.referenceForeground":      "icon.foreground",
	"problemsErrorIcon.foreground":        "editorError.foreground",
	"problemsWarningIcon.foreground":      "editorWarning.foreground",
	"problemsInfoIcon.foreground":         "editorInfo.foreground",
	"badge.background":                    "list.hoverBackground",
	"badge.foreground":                    "foreground",
	"input.placeholderForeground":         "descriptionForeground",
	"editor.findMatchBorder":              "focusBorder",
}

func preparePencodeTheme(id string, theme *syntax.Theme, source string) (pencodeTheme, error) {
	defaultID := "dark-plus"
	if theme.Type == "light" {
		defaultID = "light-plus"
	}
	defaults, err := syntax.BuiltinTheme(defaultID)
	if err != nil {
		return pencodeTheme{}, err
	}
	color := func(key string) (syntax.Color, error) {
		for parent := key; parent != ""; parent = pencodeColorParents[parent] {
			if value, ok := vscodetheme.LookupColor(&theme.Colors, parent); ok {
				return value, nil
			}
		}
		switch key {
		case "editor.background":
			return theme.EditorBackground(), nil
		case "editorGutter.background":
			return theme.EditorGutterBackground(), nil
		case "editor.foreground":
			return theme.EditorForeground(), nil
		case "editorCursor.foreground":
			return themeForeground(theme, theme.Colors.EditorCursorForeground), nil
		}
		for parent := key; parent != ""; parent = pencodeColorParents[parent] {
			if value, ok := vscodetheme.LookupColor(&defaults.Colors, parent); ok {
				return value, nil
			}
		}
		decoration := func(dark, light syntax.Color) syntax.Color {
			if theme.Type == "light" {
				return light
			}
			return dark
		}
		switch key {
		case "symbolIcon.methodForeground", "symbolIcon.functionForeground", "symbolIcon.constructorForeground":
			return decoration(syntax.Color{R: 177, G: 128, B: 215, A: 255}, syntax.Color{R: 101, G: 45, B: 144, A: 255}), nil
		case "symbolIcon.fieldForeground", "symbolIcon.variableForeground", "symbolIcon.constantForeground", "symbolIcon.enumeratorMemberForeground":
			return decoration(syntax.Color{R: 117, G: 190, B: 255, A: 255}, syntax.Color{R: 0, G: 112, B: 193, A: 255}), nil
		case "symbolIcon.classForeground", "symbolIcon.enumeratorForeground", "symbolIcon.eventForeground", "symbolIcon.folderForeground":
			return decoration(syntax.Color{R: 238, G: 157, B: 40, A: 255}, syntax.Color{R: 158, G: 106, B: 3, A: 255}), nil
		case "symbolIcon.interfaceForeground", "symbolIcon.structForeground", "symbolIcon.typeParameterForeground":
			return decoration(syntax.Color{R: 78, G: 201, B: 176, A: 255}, syntax.Color{R: 0, G: 128, B: 112, A: 255}), nil
		case "symbolIcon.moduleForeground", "symbolIcon.propertyForeground", "symbolIcon.unitForeground", "symbolIcon.numberForeground":
			return decoration(syntax.Color{R: 220, G: 180, B: 92, A: 255}, syntax.Color{R: 160, G: 108, B: 0, A: 255}), nil
		case "symbolIcon.keywordForeground", "symbolIcon.operatorForeground":
			return decoration(syntax.Color{R: 197, G: 134, B: 192, A: 255}, syntax.Color{R: 175, G: 0, B: 219, A: 255}), nil
		case "debugIcon.startForeground":
			return decoration(syntax.Color{R: 137, G: 209, B: 133, A: 255}, syntax.Color{R: 56, G: 142, B: 60, A: 255}), nil
		case "debugIcon.continueForeground", "debugIcon.stepOverForeground":
			return decoration(syntax.Color{R: 117, G: 190, B: 255, A: 255}, syntax.Color{R: 0, G: 122, B: 204, A: 255}), nil
		case "debugIcon.stepIntoForeground":
			return decoration(syntax.Color{R: 78, G: 201, B: 176, A: 255}, syntax.Color{R: 0, G: 128, B: 112, A: 255}), nil
		case "debugIcon.stepOutForeground":
			return decoration(syntax.Color{R: 197, G: 157, B: 241, A: 255}, syntax.Color{R: 133, G: 68, B: 173, A: 255}), nil
		case "debugIcon.pauseForeground", "debugIcon.restartForeground":
			return decoration(syntax.Color{R: 220, G: 180, B: 92, A: 255}, syntax.Color{R: 160, G: 108, B: 0, A: 255}), nil
		case "debugIcon.stopForeground", "debugIcon.breakpointForeground":
			return decoration(syntax.Color{R: 244, G: 112, B: 112, A: 255}, syntax.Color{R: 196, G: 43, B: 43, A: 255}), nil
		case "editorError.foreground", "problemsErrorIcon.foreground", "notificationsErrorIcon.foreground":
			return decoration(syntax.Color{R: 244, G: 135, B: 113, A: 255}, syntax.Color{R: 232, G: 17, B: 35, A: 255}), nil
		case "editorWarning.foreground", "problemsWarningIcon.foreground", "notificationsWarningIcon.foreground":
			return decoration(syntax.Color{R: 204, G: 167, B: 0, A: 255}, syntax.Color{R: 191, G: 136, B: 3, A: 255}), nil
		case "editorInfo.foreground", "problemsInfoIcon.foreground", "notificationsInfoIcon.foreground":
			return decoration(syntax.Color{R: 117, G: 190, B: 255, A: 255}, syntax.Color{R: 26, G: 133, B: 255, A: 255}), nil
		case "editorHint.foreground":
			return decoration(syntax.Color{R: 178, G: 178, B: 178, A: 255}, syntax.Color{R: 108, G: 108, B: 108, A: 255}), nil
		case "scmGraph.foreground1":
			return decoration(syntax.Color{R: 70, G: 166, B: 239, A: 255}, syntax.Color{R: 0, G: 109, B: 190, A: 255}), nil
		case "scmGraph.foreground2":
			return decoration(syntax.Color{R: 202, G: 102, B: 233, A: 255}, syntax.Color{R: 140, G: 54, B: 176, A: 255}), nil
		case "scmGraph.foreground3":
			return decoration(syntax.Color{R: 227, G: 161, B: 90, A: 255}, syntax.Color{R: 184, G: 100, B: 0, A: 255}), nil
		case "scmGraph.foreground4":
			return decoration(syntax.Color{R: 109, G: 196, B: 139, A: 255}, syntax.Color{R: 40, G: 122, B: 56, A: 255}), nil
		case "scmGraph.foreground5":
			return decoration(syntax.Color{R: 235, G: 115, B: 115, A: 255}, syntax.Color{R: 196, G: 57, B: 57, A: 255}), nil
		case "scmGraph.foreground6":
			return decoration(syntax.Color{R: 100, G: 199, B: 213, A: 255}, syntax.Color{R: 0, G: 127, B: 140, A: 255}), nil
		case "editor.findMatchHighlightBackground":
			return syntax.Color{R: 234, G: 92, A: 85}, nil
		case "editor.findMatchBackground":
			return syntax.Color{R: 234, G: 92, A: 160}, nil
		case "diffEditor.insertedLineBackground":
			return syntax.Color{R: 40, G: 167, B: 69, A: 48}, nil
		case "diffEditor.removedLineBackground":
			return syntax.Color{R: 220, G: 53, B: 69, A: 48}, nil
		case "diffEditor.insertedTextBackground":
			return syntax.Color{R: 40, G: 167, B: 69, A: 96}, nil
		case "diffEditor.removedTextBackground":
			return syntax.Color{R: 220, G: 53, B: 69, A: 96}, nil
		// VS Code's default Git decoration colors; themes may still override them.
		case "gitDecoration.addedResourceForeground", "gitDecoration.untrackedResourceForeground", "testing.iconPassed":
			return decoration(syntax.Color{R: 129, G: 184, B: 139, A: 255}, syntax.Color{R: 88, G: 124, B: 12, A: 255}), nil
		case "gitDecoration.modifiedResourceForeground":
			return decoration(syntax.Color{R: 226, G: 192, B: 141, A: 255}, syntax.Color{R: 137, G: 85, B: 3, A: 255}), nil
		case "gitDecoration.deletedResourceForeground":
			return decoration(syntax.Color{R: 199, G: 78, B: 57, A: 255}, syntax.Color{R: 173, G: 7, B: 7, A: 255}), nil
		case "gitDecoration.renamedResourceForeground":
			return decoration(syntax.Color{R: 115, G: 201, B: 145, A: 255}, syntax.Color{R: 0, G: 113, B: 0, A: 255}), nil
		case "gitDecoration.conflictingResourceForeground":
			return decoration(syntax.Color{R: 228, G: 103, B: 107, A: 255}, syntax.Color{R: 173, G: 7, B: 7, A: 255}), nil
		case "gitDecoration.ignoredResourceForeground":
			return decoration(syntax.Color{R: 140, G: 140, B: 140, A: 255}, syntax.Color{R: 142, G: 142, B: 142, A: 255}), nil
		}
		return syntax.Color{}, fmt.Errorf("unknown workbench theme color %q", key)
	}
	var css strings.Builder
	var variables strings.Builder
	variables.WriteString("\n.pencode-root {")
	resolvedVariables := make(map[string]string)
	resolve := func(name string) (string, error) {
		if hex, ok := resolvedVariables[name]; ok {
			return hex, nil
		}
		value, err := color(strings.ReplaceAll(name, "-", "."))
		if err != nil {
			return "", err
		}
		hex := value.Hex()
		resolvedVariables[name] = hex
		variables.WriteString("--vscode-")
		variables.WriteString(name)
		variables.WriteByte(':')
		variables.WriteString(hex)
		variables.WriteByte(';')
		return hex, nil
	}
	// Extension sheets use the full tab palette even when the editor omits borders.
	for _, name := range [...]string{"tab-border", "tab-activeBorder", "tab-inactiveBackground"} {
		if _, err := resolve(name); err != nil {
			return pencodeTheme{}, err
		}
	}
	css.Grow(len(source))
	// Resolve the CSS template once; frames and theme switches reuse the result.
	const prefix = "var(--vscode-"
	for {
		before, rest, found := strings.Cut(source, prefix)
		css.WriteString(before)
		if !found {
			break
		}
		name, after, closed := strings.Cut(rest, ")")
		if !closed {
			return pencodeTheme{}, fmt.Errorf("unclosed workbench theme color")
		}
		hex, err := resolve(name)
		if err != nil {
			return pencodeTheme{}, err
		}
		css.WriteString(hex)
		source = after
	}
	// Darken the frame behind the panels without changing editor or launcher colors.
	if bg := resolvedVariables["editor-background"]; bg != "" {
		shade := 60
		if theme.Type == "light" {
			shade = 6
		}
		fmt.Fprintf(&css, "\n.pencode-workspace-root { background: color-mix(in srgb, #000 %d%%, %s); }", shade, bg)
	}
	// A borderless tab needs its own fill when it shares the editor background.
	if bg := resolvedVariables["tab-activeBackground"]; bg != "" && bg == resolvedVariables["editor-background"] {
		fmt.Fprintf(&css, "\n.pencode-tab.active { background: color-mix(in srgb, %s 12%%, %s); }", resolvedVariables["tab-activeForeground"], bg)
	}
	// Extension previews share the editor's TextMate palette, including colors
	// that the workbench chrome itself does not use.
	for _, token := range [...]struct{ name, scope string }{
		{"keyword", "keyword"}, {"operator", "keyword.operator"},
		{"string", "string"}, {"number", "constant.numeric"},
		{"comment", "comment"}, {"type", "entity.name.type"},
		{"function", "entity.name.function"},
	} {
		resolvedVariables["syntax-"+token.name] = theme.Resolve(token.scope).Foreground.Hex()
	}
	variables.WriteByte('}')
	css.WriteString(variables.String())
	result := pencodeTheme{id: id, theme: theme, css: css.String(), variables: resolvedVariables, icons: make(map[pencodeIconKey]string, len(pencodeThemeIcons)+6)}
	addIcon := func(key pencodeIconKey) error {
		if _, exists := result.icons[key]; exists {
			return nil
		}
		value, err := color(key.foreground)
		if err != nil {
			return err
		}
		result.icons[key] = key.source + "?foreground=" + value.Hex()[1:]
		return nil
	}
	for _, icon := range pencodeThemeIcons {
		if err := addIcon(pencodeIconKey{icon.source, icon.foreground}); err != nil {
			return pencodeTheme{}, err
		}
	}
	for _, button := range drawerButtons {
		if err := addIcon(pencodeIconKey{button.source, "icon.foreground"}); err != nil {
			return pencodeTheme{}, err
		}
	}
	for _, severity := range pencodeProblemSeverities {
		if err := addIcon(severity.icon); err != nil {
			return pencodeTheme{}, err
		}
	}
	for _, icon := range pencodeCompletionIcons {
		if err := addIcon(icon); err != nil {
			return pencodeTheme{}, err
		}
	}
	for _, name := range []string{"add", "remove", "edit", "ellipsis", "list", "list-expand", "chevron-down", "git-commit", "git-branch", "git-fetch", "repo", "repo-pull", "repo-push", "git-merge-abort", "check", "copy", "circle-filled", "chevron-right", "arrow-right", "arrow-up", "folder", "folder-opened", "file-text", "globe", "code", "refresh-cw", "close", "discard", "debug-start", "debug-stop", "debug-pause"} {
		if err := addIcon(pencodeIconKey{"icons/" + name + ".svg", "icon.foreground"}); err != nil {
			return pencodeTheme{}, err
		}
	}
	// Retained rows and tabs select their foreground without rebuilding SVGs.
	for _, key := range [...]pencodeIconKey{
		{"icons/history.svg", "icon.foreground"},
		{"icons/search.svg", "activityBar.foreground"},
		{"icons/ellipsis.svg", "activityBar.foreground"},
		{"icons/folders.svg", "activityBar.foreground"},
		{"icons/folders.svg", "activityBar.inactiveForeground"},
		{"icons/code-graph.svg", "activityBar.foreground"},
		{"icons/code-graph.svg", "activityBar.inactiveForeground"},
		{"icons/code-graph.svg", "icon.foreground"},
		{"icons/info.svg", "notificationsInfoIcon.foreground"},
		{"icons/warning.svg", "notificationsWarningIcon.foreground"},
		{"icons/error.svg", "notificationsErrorIcon.foreground"},
		{"icons/debug-pause.svg", "debugIcon.pauseForeground"},
		{"icons/circle-filled.svg", "debugIcon.breakpointForeground"},
		{"icons/git-commit.svg", "button.foreground"},
		{"icons/refresh-cw.svg", "button.foreground"},
		{"icons/arrow-right.svg", "button.foreground"},
		{"icons/file-text.svg", "icon.foreground"},
		{"icons/file-text.svg", "descriptionForeground"},
		{"icons/file-text.svg", "textLink.foreground"},
		{"icons/file-text.svg", "list.activeSelectionForeground"},
		{"icons/file-text.svg", "tab.activeForeground"},
		{"icons/file-text.svg", "tab.inactiveForeground"},
		{"icons/close.svg", "tab.activeForeground"},
		{"icons/close.svg", "tab.inactiveForeground"},
	} {
		if err := addIcon(key); err != nil {
			return pencodeTheme{}, err
		}
	}
	border, err := color("window.activeBorder")
	if err != nil {
		return pencodeTheme{}, err
	}
	guide, err := color("editorRuler.foreground")
	if err != nil {
		return pencodeTheme{}, err
	}
	result.border, result.guide = pencodeSyntaxColor(border), pencodeSyntaxColor(guide)
	link, err := color("textLink.foreground")
	if err != nil {
		return pencodeTheme{}, err
	}
	result.link = pencodeSyntaxColor(link)
	for i, key := range [...]string{"scmGraph.foreground1", "scmGraph.foreground2", "scmGraph.foreground3", "scmGraph.foreground4", "scmGraph.foreground5", "scmGraph.foreground6", "gitDecoration.modifiedResourceForeground"} {
		value, err := color(key)
		if err != nil {
			return pencodeTheme{}, err
		}
		result.gitAnnotation[i] = pencodeSyntaxColor(value)
		result.gitAnnotation[i].A *= .18
	}
	for i, key := range [...]string{"editor.findMatchHighlightBackground", "editor.findMatchBackground", "editor.findMatchBorder"} {
		value, err := color(key)
		if err != nil {
			return pencodeTheme{}, err
		}
		result.findColors[i] = pencodeSyntaxColor(value)
	}
	for severity, key := range [...]string{"editorInfo.foreground", "editorError.foreground", "editorWarning.foreground", "editorInfo.foreground", "editorHint.foreground"} {
		value, err := color(key)
		if err != nil {
			return pencodeTheme{}, err
		}
		result.diagnosticColors[severity] = pencodeSyntaxColor(value)
	}
	result.unusedOpacity = 170.0 / 255 // VS Code's dark default, #000a.
	if theme.Type == "light" {
		result.unusedOpacity = 119.0 / 255 // #0007
	}
	if value, ok := theme.Colors.CustomColor("editorUnnecessaryCode.opacity"); ok {
		result.unusedOpacity = float32(value.A) / 255
	}
	result.bracket = result.link
	if value, ok := theme.Colors.CustomColor("editorBracketHighlight.foreground1"); ok {
		result.bracket = pencodeSyntaxColor(value)
	}
	result.bracketBackground = result.bracket
	result.bracketBackground.A *= .25
	if value, ok := theme.Colors.CustomColor("editorBracketMatch.background"); ok {
		result.bracketBackground = pencodeSyntaxColor(value)
	}
	selection, err := color("editor.selectionBackground")
	if err != nil {
		return pencodeTheme{}, err
	}
	result.matchBackground = pencodeSyntaxColor(selection)
	result.matchBackground.A *= .55
	if value, ok := theme.Colors.CustomColor("editor.selectionHighlightBackground"); ok {
		result.matchBackground = pencodeSyntaxColor(value)
	}
	result.matchBorder = pencodeSyntaxColor(theme.EditorForeground())
	result.matchBorder.A *= .4
	if value, ok := theme.Colors.CustomColor("editor.selectionHighlightBorder"); ok {
		result.matchBorder = pencodeSyntaxColor(value)
	}
	result.editorColors = pencodeTextFieldColors{
		background: pencodeSyntaxColor(theme.EditorBackground()),
		caret:      pencodeSyntaxColor(themeForeground(theme, theme.Colors.EditorCursorForeground)),
		selection:  pencodeSyntaxColor(selection),
	}
	activeBackground, err := color("list.activeSelectionBackground")
	if err != nil {
		return pencodeTheme{}, err
	}
	activeForeground, err := color("list.activeSelectionForeground")
	if err != nil {
		return pencodeTheme{}, err
	}
	active := engineui.ColorSurface(pencodeSyntaxColor(activeBackground))
	text := pencodeSyntaxColor(activeForeground)
	result.selectStyle = engineui.HTMLSelectStyle{
		Item: engineui.NewStateStyle(engineui.SurfaceStyle{}).WithHovered(active).WithPressed(active).WithSelected(active),
		Text: engineui.NewStateStyle(graphics.ColorRGBA{}).WithHovered(text).WithPressed(text).WithSelected(text),
	}
	return result, nil
}

func (model *workspaceModel) themedIcon(source, foreground string) string {
	if theme := model.workbenchTheme; theme != nil {
		key := pencodeIconKey{source, foreground}
		if value, ok := theme.icons[key]; ok {
			return value
		}
		_, builtin := theme.icons[pencodeIconKey{source, "icon.foreground"}]
		_, extension := model.extensionIcons[source]
		if builtin || extension {
			if base, ok := theme.icons[pencodeIconKey{"icons/file-text.svg", foreground}]; ok {
				value := source + strings.TrimPrefix(base, "icons/file-text.svg")
				theme.icons[key] = value
				return value
			}
		}
	}
	return source
}

// The native CSS renderer consumes concrete colors. Resolve extension theme
// tokens at view creation, using the same palette as the workbench stylesheet.
func (theme *pencodeTheme) resolveCSS(source string) string {
	const prefix = "var(--vscode-"
	if theme == nil || !strings.Contains(source, prefix) {
		return source
	}
	var resolved strings.Builder
	resolved.Grow(len(source))
	for {
		before, rest, found := strings.Cut(source, prefix)
		resolved.WriteString(before)
		if !found {
			break
		}
		name, after, closed := strings.Cut(rest, ")")
		if !closed {
			resolved.WriteString(prefix)
			resolved.WriteString(rest)
			break
		}
		if value, ok := theme.variables[name]; ok {
			resolved.WriteString(value)
		} else {
			resolved.WriteString(prefix)
			resolved.WriteString(name)
			resolved.WriteByte(')')
		}
		source = after
	}
	return resolved.String()
}

func (model *workspaceModel) syncWorkbenchTheme(world *module.Content) {
	theme := model.workbenchTheme
	if theme == nil {
		return
	}
	world.HTMLSetCSS(model.surface, theme.css)
	if current, ok := world.Get[engineui.HTMLSelectStyle](model.surface); !ok || current.Item.Selected != theme.selectStyle.Item.Selected {
		_ = world.Insert(model.surface, theme.selectStyle)
	}
	if border, ok := world.Get[scene.UIShape2D[scene.UIBorder]](model.windowBorder); ok && border.Shape.Border != theme.border {
		world.Mut[scene.UIShape2D[scene.UIBorder]](model.windowBorder).Shape.Border = theme.border
	}
}
