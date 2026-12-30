package workbench

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/mgl32"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/configuration"
	"github.com/pencode-labs/pencode/internal/localstate"
	"github.com/pencode-labs/pencode/peb"
)

const (
	pencodeDefaultFontSize    = 13
	pencodeMinFontSize        = 10
	pencodeMaxFontSize        = 32
	pencodeDefaultUIFontSize  = 14
	pencodeMinUIFontSize      = 10
	pencodeMaxUIFontSize      = 20
	pencodeDefaultEditorWidth = 100
	pencodeMinEditorWidth     = 20
	pencodeMaxEditorWidth     = 100
	pencodeEditorWidthStep    = 5
	pencodeDefaultZoom        = 100
	pencodeMinZoom            = 70
	pencodeMaxZoom            = 150
)

type pencodeShortcutAction uint8

const (
	pencodeShortcutSave pencodeShortcutAction = iota
	pencodeShortcutUndo
	pencodeShortcutRedo
	pencodeShortcutFind
	pencodeShortcutReplace
	pencodeShortcutQuickOpen
	pencodeShortcutClose
	pencodeShortcutNext
	pencodeShortcutPrevious
	pencodeShortcutSidebar
	pencodeShortcutZoomIn
	pencodeShortcutZoomOut
	pencodeShortcutZoomReset
	pencodeShortcutSettings
	pencodeShortcutNewUntitled
	pencodeShortcutOpenFolder
	pencodeShortcutNewWindow
	pencodeShortcutCount
)

type pencodeKeybinding struct {
	Key     input.KeyCode `json:"key"`
	Primary bool          `json:"primary,omitempty"`
	Control bool          `json:"control,omitempty"`
	Super   bool          `json:"super,omitempty"`
	Shift   bool          `json:"shift,omitempty"`
	Alt     bool          `json:"alt,omitempty"`
}

type pencodeShortcutDefinition struct {
	id, ref, name string
	defaultKey    pencodeKeybinding
}

var pencodeShortcutDefinitions = [...]pencodeShortcutDefinition{
	{"save", "shortcut-save", "保存文件", pencodeKeybinding{Key: input.KeyS, Primary: true}},
	{"undo", "shortcut-undo", "撤销", pencodeKeybinding{Key: input.KeyZ, Primary: true}},
	{"redo", "shortcut-redo", "重做", pencodeKeybinding{Key: input.KeyY, Primary: true}},
	{"find", "shortcut-find", "查找", pencodeKeybinding{Key: input.KeyF, Primary: true}},
	{"replace", "shortcut-replace", "替换", pencodeKeybinding{Key: input.KeyH, Primary: true}},
	{"quick-open", "shortcut-quick-open", "快速打开文件或文件夹", pencodeKeybinding{Key: input.KeyP, Primary: true}},
	{"close", "shortcut-close", "关闭标签", pencodeKeybinding{Key: input.KeyW, Primary: true}},
	{"next", "shortcut-next", "下一个标签", pencodeKeybinding{Key: input.KeyTab, Control: true}},
	{"previous", "shortcut-previous", "上一个标签", pencodeKeybinding{Key: input.KeyTab, Control: true, Shift: true}},
	{"sidebar", "shortcut-sidebar", "切换侧栏", pencodeKeybinding{Key: input.KeyB, Primary: true}},
	{"zoom-in", "shortcut-zoom-in", "放大界面", pencodeKeybinding{Key: input.KeyEqual, Primary: true}},
	{"zoom-out", "shortcut-zoom-out", "缩小界面", pencodeKeybinding{Key: input.KeyMinus, Primary: true}},
	{"zoom-reset", "shortcut-zoom-reset", "重置缩放", pencodeKeybinding{Key: input.KeyNum0, Primary: true}},
	{"settings", "shortcut-settings", "打开设置", pencodeKeybinding{Key: input.KeyComma, Primary: true}},
	{"new-untitled", "shortcut-new-untitled", "新建临时文本文件", pencodeKeybinding{Key: input.KeyN, Primary: true}},
	{"open-folder", "shortcut-open-folder", "打开文件夹", pencodeKeybinding{Key: input.KeyO, Primary: true}},
	{"new-window", "shortcut-new-window", "新建窗口", pencodeKeybinding{Key: input.KeyN, Primary: true, Shift: true}},
}

type pencodeSettings struct {
	DebugAdapterPaths map[string]string                       `json:"debugAdapterPaths,omitempty"`
	LanguageServers   map[string]string                       `json:"languageServers,omitempty"`
	ServerPaths       map[string]string                       `json:"languageServerPaths,omitempty"`
	Pprof             *bool                                   `json:"pprof,omitempty"`
	Bindings          map[string]pencodeKeybinding            `json:"bindings"`
	Keymaps           map[string]map[string]pencodeKeybinding `json:"keymaps,omitempty"`
	Extensions        map[string]peb.SettingValues            `json:"extensions,omitempty"`
	CodeFont          string                                  `json:"codeFont"`
	UIFont            string                                  `json:"uiFont"`
	Language          string                                  `json:"language"`
	Theme             string                                  `json:"theme"`
	IconTheme         string                                  `json:"iconTheme"`
	Keymap            string                                  `json:"keymap"`
	configuration.LocalHistorySettings
	FontSize    int `json:"fontSize"`
	UIFontSize  int `json:"uiFontSize"`
	EditorWidth int `json:"editorWidth"`
	Zoom        int `json:"zoom"`
}

func defaultPencodeSettings() pencodeSettings {
	settings := pencodeSettings{
		LocalHistorySettings: configuration.DefaultLocalHistory(),
		FontSize:             pencodeDefaultFontSize, UIFontSize: pencodeDefaultUIFontSize,
		EditorWidth: pencodeDefaultEditorWidth,
		CodeFont:    defaultPencodeFont(runtime.GOOS), UIFont: defaultUIFontSelection(), Zoom: pencodeDefaultZoom,
		Theme: pencodeDefaultTheme, Keymap: "default", Language: "zh-CN",
	}
	settings.Bindings = make(map[string]pencodeKeybinding, len(pencodeShortcutDefinitions))
	for action, definition := range pencodeShortcutDefinitions {
		settings.Bindings[definition.id] = defaultPencodeBinding(pencodeShortcutAction(action), runtime.GOOS)
	}
	for _, entry := range pencodeExtraShortcuts {
		settings.Bindings[entry.id] = entry.defaultBinding(runtime.GOOS)
	}
	return settings
}

func defaultPencodeBinding(action pencodeShortcutAction, goos string) pencodeKeybinding {
	if action == pencodeShortcutRedo && goos == "darwin" {
		return pencodeKeybinding{Key: input.KeyZ, Primary: true, Shift: true}
	}
	if action == pencodeShortcutReplace && goos == "darwin" {
		return pencodeKeybinding{Key: input.KeyF, Primary: true, Alt: true}
	}
	return pencodeShortcutDefinitions[action].defaultKey
}

func pencodeSettingsPath() (string, error) {
	if runtime.GOOS == "js" {
		return "settings.json", nil
	}
	directory, err := configuration.Directory()
	if err != nil {
		return "", err
	}
	return filepath.Join(directory, "settings.json"), nil
}

func loadPencodeSettings() (pencodeSettings, string) {
	settings := defaultPencodeSettings()
	file, err := pencodeSettingsPath()
	if err != nil {
		return settings, ""
	}
	data, err := localstate.Read(file)
	if err != nil {
		return settings, file
	}
	return parsePencodeSettings(data), file
}

func parsePencodeSettings(data []byte) pencodeSettings {
	settings := defaultPencodeSettings()
	saved := pencodeSettings{LocalHistorySettings: settings.LocalHistorySettings}
	if json.Unmarshal(data, &saved) != nil {
		return settings
	}
	if saved.FontSize >= pencodeMinFontSize && saved.FontSize <= pencodeMaxFontSize {
		settings.FontSize = saved.FontSize
	}
	if saved.UIFontSize >= pencodeMinUIFontSize && saved.UIFontSize <= pencodeMaxUIFontSize {
		settings.UIFontSize = saved.UIFontSize
	}
	if saved.EditorWidth >= pencodeMinEditorWidth && saved.EditorWidth <= pencodeMaxEditorWidth {
		settings.EditorWidth = saved.EditorWidth
	}
	if saved.CodeFont != "" {
		settings.CodeFont = saved.CodeFont
	}
	if saved.UIFont != "" {
		settings.UIFont = saved.UIFont
	}
	if saved.Zoom >= pencodeMinZoom && saved.Zoom <= pencodeMaxZoom {
		settings.Zoom = saved.Zoom
	}
	if saved.Theme != "" {
		settings.Theme = saved.Theme
	}
	if saved.Language != "" {
		settings.Language = saved.Language
	}
	saved.LocalHistorySettings.Validate()
	settings.LocalHistorySettings = saved.LocalHistorySettings
	settings.DebugAdapterPaths = saved.DebugAdapterPaths
	settings.LanguageServers, settings.ServerPaths = saved.LanguageServers, saved.ServerPaths
	settings.Extensions = saved.Extensions
	settings.Pprof = saved.Pprof
	settings.IconTheme = saved.IconTheme
	if saved.Keymap != "" {
		settings.Keymap = saved.Keymap
	}
	settings.Keymaps = saved.Keymaps
	for name, bindings := range settings.Keymaps {
		if name == "" || name == settings.Keymap {
			delete(settings.Keymaps, name)
			continue
		}
		settings.Keymaps[name] = resolvePencodeBindings(bindings)
	}
	if settings.Keymap != "default" && settings.Keymaps["default"] == nil {
		if settings.Keymaps == nil {
			settings.Keymaps = make(map[string]map[string]pencodeKeybinding)
		}
		settings.Keymaps["default"] = defaultPencodeSettings().Bindings
	}
	settings.Bindings = resolvePencodeBindings(saved.Bindings)
	return settings
}

func (model *workspaceModel) ensureSettings() {
	if model.settings.FontSize != 0 {
		return
	}
	model.settings = defaultPencodeSettings()
	model.refreshSettingsLabels()
}

func (model *workspaceModel) refreshSettingsLabels() {
	model.editorStyle = "font-size:" + strconv.Itoa(model.settings.FontSize) + "px"
	model.editorWidthLabel = strconv.Itoa(model.settings.EditorWidth) + "%"
	model.fontSizeLabel = strconv.Itoa(model.settings.FontSize) + " px"
	model.uiFontSizeLabel = strconv.Itoa(model.settings.UIFontSize) + " px"
	model.zoomLabel = strconv.Itoa(model.settings.Zoom) + "%"
	for i, command := range debugCommands {
		model.debugTitles[i] = model.shortcutTitle(command.name, command.binding)
	}
	for action, definition := range pencodeShortcutDefinitions {
		model.shortcutLabels[action] = model.settings.Bindings[definition.id].label(runtime.GOOS)
		model.shortcutAriaLabels[action] = model.tr(definition.name) + ": " + model.shortcutLabels[action]
	}
}

func (model *workspaceModel) saveSettings() {
	if model.settingsRemote {
		model.saveRemoteSettings()
		return
	}
	if model.settingsPath == "" {
		model.settingsFeedback = model.tr("无法确定设置文件位置")
		return
	}
	data, err := json.MarshalIndent(model.settings, "", "  ")
	if err == nil {
		if runtime.GOOS == "js" {
			err = localstate.Write(model.settingsPath, data)
		} else {
			err = configuration.Save(context.Background(), filepath.Dir(model.settingsPath), append(data, '\n'))
		}
	}
	if err != nil {
		model.settingsFeedback = fmt.Sprintf(model.tr("保存设置失败：%v"), err)
	} else {
		model.settingsFeedback = ""
	}
}

func (binding pencodeKeybinding) matches(state *input.State, goos string) bool {
	if binding.Key == 0 || state == nil || !state.KeyPressed(binding.Key) {
		return false
	}
	modifiers := state.KeyModifiers(binding.Key)
	control := modifiers&input.ModifierControl != 0
	super := modifiers&input.ModifierSuper != 0
	shift := modifiers&input.ModifierShift != 0
	alt := modifiers&input.ModifierAlt != 0
	wantControl := binding.Control || binding.Primary && goos != "darwin"
	wantSuper := binding.Super || binding.Primary && goos == "darwin"
	return control == wantControl && super == wantSuper && shift == binding.Shift && alt == binding.Alt
}

// Global commands must leave printable, unmodified keys to the focused input.
// Navigation inside a menu or dialog uses matches directly and owns its keys.
func (binding pencodeKeybinding) matchesGlobal(world *module.Content, state *input.State, goos string) bool {
	return binding.matches(state, goos) && !binding.textInputOwnsKey(world)
}

func (binding pencodeKeybinding) textInputOwnsKey(world *module.Content) bool {
	if world != nil && binding.Key >= input.KeySpace && binding.Key <= input.KeyGraveAccent && !binding.Primary && !binding.Control && !binding.Super && !binding.Alt {
		_, ok := world.Get[engineui.TextField](world.FocusedControl())
		return ok
	}
	return false
}

func (binding pencodeKeybinding) label(goos string) string {
	var label strings.Builder
	if binding.Primary {
		if goos == "darwin" {
			label.WriteString("Cmd+")
		} else {
			label.WriteString("Ctrl+")
		}
	}
	if binding.Control {
		label.WriteString("Ctrl+")
	}
	if binding.Super {
		if goos == "darwin" {
			label.WriteString("Cmd+")
		} else {
			label.WriteString("Super+")
		}
	}
	if binding.Shift {
		label.WriteString("Shift+")
	}
	if binding.Alt {
		if goos == "darwin" {
			label.WriteString("Option+")
		} else {
			label.WriteString("Alt+")
		}
	}
	label.WriteString(pencodeKeyLabel(binding.Key))
	return label.String()
}

func pencodeKeyLabel(key input.KeyCode) string {
	if key == 0 {
		return "未设置"
	}
	for name, code := range pencodeShortcutKeys {
		if code == key {
			return name
		}
	}
	return "?"
}

func validPencodeKeybinding(binding pencodeKeybinding) bool {
	if binding.Key == 0 {
		return binding == (pencodeKeybinding{})
	}
	for _, code := range pencodeShortcutKeys {
		if code == binding.Key {
			return true
		}
	}
	return false
}

var pencodeCaptureKeys = func() []input.KeyCode {
	keys := make([]input.KeyCode, 0, len(pencodeShortcutKeys))
	for _, code := range pencodeShortcutKeys {
		keys = append(keys, code)
	}
	slices.Sort(keys)
	return keys
}()

func pencodeCapturedBinding(state *input.State, goos string) (pencodeKeybinding, bool) {
	for _, key := range pencodeCaptureKeys {
		if !state.KeyPressed(key) {
			continue
		}
		modifiers := state.KeyModifiers(key)
		control := modifiers&input.ModifierControl != 0
		super := modifiers&input.ModifierSuper != 0
		binding := pencodeKeybinding{
			Key: key, Shift: modifiers&input.ModifierShift != 0,
			Alt: modifiers&input.ModifierAlt != 0,
		}
		if goos == "darwin" && super {
			binding.Primary = true
			binding.Control = control
		} else if goos != "darwin" && control {
			binding.Primary = true
			binding.Super = super
		} else {
			binding.Control, binding.Super = control, super
		}
		return binding, true
	}
	return pencodeKeybinding{}, false
}

func (model *workspaceModel) syncZoom(world *module.Content) {
	if model == nil || world == nil || !world.IsAlive(model.surface) {
		return
	}
	model.ensureSettings()
	zoom := float32(model.settings.Zoom) / 100
	if runtime.GOOS == "darwin" && model.app != nil && model.app.Context != nil && model.session != nil && model.session.active != nil && model.session.active.model == model {
		height := pencodeNativeTitlebarHeight(float64(model.settings.Zoom) / 100)
		if model.windowTitlebarHeight != height {
			model.app.Context.SetTitleBarHeight(height)
			model.windowTitlebarHeight = height
		}
	}
	width, height := float32(0), float32(0)
	if model.app != nil {
		viewportWidth, viewportHeight := model.app.GetViewport()
		width, height = float32(viewportWidth), float32(viewportHeight)
	}
	if (width <= 0 || height <= 0) && model.viewportWidth > 0 && model.viewportHeight > 0 {
		width, height = model.viewportWidth, model.viewportHeight
	}
	if width <= 0 || height <= 0 {
		if viewport, ok := world.Resource[scene.ViewportSize](); ok {
			width, height = viewport.Width, viewport.Height
		}
	}
	if width <= 0 || height <= 0 {
		if html, ok := world.Get[htmlui.Surface](model.surface); ok {
			width, height = html.Width, html.Height
		}
	}
	if width <= 0 || height <= 0 {
		return
	}
	if runtime.GOOS == "js" && model.session != nil && model.session.visualHeight > 0 {
		height = min(height, model.session.visualHeight)
	}
	model.viewportWidth, model.viewportHeight = width, height
	model.syncDrawer(world, width/zoom)
	if size, ok := world.Get[scene.Size2D](model.windowBorder); ok && (size.Width != width || size.Height != height) {
		updated := world.Mut[scene.Size2D](model.windowBorder)
		updated.Width, updated.Height = width, height
	}
	pixelRatio := float32(1)
	if model.app != nil && model.app.Context != nil {
		pixelRatio = float32(model.app.Context.DevicePixelRatio())
	}
	radius := pencodeWindowBorderRadius(pixelRatio)
	if border, ok := world.Get[scene.UIShape2D[scene.UIBorder]](model.windowBorder); ok && border.Shape.Radius != radius {
		world.Mut[scene.UIShape2D[scene.UIBorder]](model.windowBorder).Shape.Radius = radius
	}
	htmlWidth, htmlHeight := float32(0), float32(0)
	if model.settings.Zoom != pencodeDefaultZoom {
		htmlWidth, htmlHeight = width/zoom, height/zoom
	} else if model.app == nil || runtime.GOOS == "js" {
		htmlWidth, htmlHeight = width, height
	}
	if html, ok := world.Get[htmlui.Surface](model.surface); ok && (html.Width != htmlWidth || html.Height != htmlHeight) {
		updated := world.Mut[htmlui.Surface](model.surface)
		updated.Width, updated.Height = htmlWidth, htmlHeight
	}
	if transform, ok := world.Get[scene.UITransform](model.surface); ok && (transform.Scale.X() != zoom || transform.Scale.Y() != zoom) {
		updated := world.Mut[scene.UITransform](model.surface)
		updated.Scale = mgl32.Vec2{zoom, zoom}
	}
}

func (model *workspaceModel) handleSettingsEvent(context *module.ContentEventContext[appProps, appState]) bool {
	if model.handleUpdateEvent(context.Ref) || model.handleStorage(context.Ref, context.Event.Checked) {
		return true
	}
	model.ensureSettings()
	if model.handleListenerSettings(context) || model.handleKeymapEvent(context) {
		return true
	}
	for _, definition := range pencodeShortcutDefinitions {
		if context.Ref == definition.ref {
			model.settingsOpen = true
			model.settingsShortcuts = true
			model.settingsToolPage = noToolSettings
			model.settingsAbout = false
			model.settingsExtensions = false
			model.capturingShortcut = true
			model.captureAction = definition.id
			model.settingsFeedback = ""
			return true
		}
	}
	switch context.Ref {
	case "pprof-enabled":
		model.settings.Pprof = new(context.Event.Checked)
		model.saveSettings()
		return true
	case "language-select":
		return model.changeLanguage(context.Event.Value)
	case "open-settings", "launcher-settings":
		if model.market != nil {
			model.market.open = false
		}
		if model.session != nil && model.session.connection != nil {
			model.session.connection.open, model.session.connection.formOpen = false, false
		}
		model.settingsOpen = !model.settingsOpen
		model.capturingShortcut = false
		return true
	case "close-settings":
		model.settingsOpen = false
		model.capturingShortcut = false
		return true
	case "settings-extensions-nav":
		model.settingsToolPage = noToolSettings
		model.settingsAbout = false
		model.settingsExtensionsExpanded = !model.settingsExtensionsExpanded
		model.settingsExtensions, model.settingsShortcuts, model.capturingShortcut = true, false, false
		model.settingsFeedback = ""
		return true
	case "reset-extension-settings":
		model.resetExtensionSettings()
		return true
	case "language-tools-refresh":
		model.startBuiltinTools("", "")
		return true
	case "settings-appearance-nav", "settings-storage-nav", "settings-shortcuts-nav", "settings-about-nav", "settings-language-servers-nav", "settings-debug-adapters-nav", "settings-remote-nav":
		switch context.Ref {
		case "settings-storage-nav":
			model.settingsToolPage = diskStorageSettings
		case "settings-remote-nav":
			model.settingsToolPage = remoteListenerSettings
		case "settings-debug-adapters-nav":
			model.settingsToolPage = debugAdapterSettings
		case "settings-language-servers-nav":
			model.settingsToolPage = languageServerSettings
		default:
			model.settingsToolPage = noToolSettings
		}
		if model.settingsToolPage == languageServerSettings || model.settingsToolPage == debugAdapterSettings {
			model.startBuiltinTools("", "")
		}
		model.settingsExtensions = false
		model.settingsShortcuts = context.Ref == "settings-shortcuts-nav"
		model.settingsAbout = context.Ref == "settings-about-nav"
		model.capturingShortcut = false
		model.settingsFeedback = ""
		return true
	case "font-decrease", "font-increase":
		delta := -1
		if context.Ref == "font-increase" {
			delta = 1
		}
		model.settings.FontSize = min(pencodeMaxFontSize, max(pencodeMinFontSize, model.settings.FontSize+delta))
		model.refreshSettingsLabels()
		model.saveSettings()
		return true
	case "editor-width-decrease", "editor-width-increase":
		delta := -pencodeEditorWidthStep
		if context.Ref == "editor-width-increase" {
			delta = pencodeEditorWidthStep
		}
		model.settings.EditorWidth = min(pencodeMaxEditorWidth, max(pencodeMinEditorWidth, model.settings.EditorWidth+delta))
		if textarea := context.World.Mut[engineui.Textarea](model.editor.control); textarea != nil {
			textarea.WrapWidthPercent = float32(model.settings.EditorWidth)
		}
		model.refreshSettingsLabels()
		model.saveSettings()
		return true
	case "ui-font-decrease", "ui-font-increase":
		delta := -1
		if context.Ref == "ui-font-increase" {
			delta = 1
		}
		model.settings.UIFontSize = min(pencodeMaxUIFontSize, max(pencodeMinUIFontSize, model.settings.UIFontSize+delta))
		model.refreshSettingsLabels()
		if html := context.World.Mut[htmlui.Surface](model.surface); html != nil {
			html.FontSize = float64(model.settings.UIFontSize)
		}
		model.saveSettings()
		return true
	case "code-font-select", "ui-font-select":
		if model.selectFont(context.Event.Value, context.Ref == "ui-font-select") {
			model.saveSettings()
		}
		return true
	case "theme-select":
		if model.selectTheme(context.Event.Value) {
			model.saveSettings()
		}
		return true
	case "icon-theme-select":
		if model.selectIconTheme(context.Event.Value) {
			model.saveSettings()
		}
		return true
	case "zoom-decrease", "zoom-increase":
		delta := -10
		if context.Ref == "zoom-increase" {
			delta = 10
		}
		model.settings.Zoom = min(pencodeMaxZoom, max(pencodeMinZoom, model.settings.Zoom+delta))
		model.refreshSettingsLabels()
		model.syncZoom(context.World)
		model.saveSettings()
		return true
	case "reset-shortcuts":
		model.settings.Bindings = defaultPencodeSettings().Bindings
		model.capturingShortcut = false
		model.refreshSettingsLabels()
		model.saveSettings()
		return true
	}
	return false
}

func (model *workspaceModel) handleShortcutKeys(world *module.Content, state *input.State, goos string) bool {
	if state == nil || state.Composing() {
		return false
	}
	// Recording and overlays own the keyboard before background command routing.
	model.ensureSettings()
	if model.projectMenu.open {
		return model.projectMenuKeys(world, state)
	}
	if model.capturingShortcut {
		if state.KeyPressed(input.KeyEscape) {
			model.capturingShortcut = false
			return true
		}
		if state.KeyPressed(input.KeyBackspace) {
			model.settings.Bindings[model.captureAction] = pencodeKeybinding{}
			model.capturingShortcut = false
			model.refreshSettingsLabels()
			model.saveSettings()
			return true
		}
		binding, ok := pencodeCapturedBinding(state, goos)
		if !ok {
			return false
		}
		if !validPencodeKeybinding(binding) {
			return true
		}
		if conflict := model.shortcutConflict(model.captureAction, binding, goos); conflict != "" {
			model.settingsFeedback = model.tr("快捷键已用于") + conflict
			return true
		}
		model.settings.Bindings[model.captureAction] = binding
		model.capturingShortcut = false
		model.refreshSettingsLabels()
		model.saveSettings()
		return true
	}
	if model.settingsOpen {
		if model.uiKey(state, input.KeyEscape) || model.commandMatches("settings", state, goos) {
			model.settingsOpen = false
			return true
		}
		return false
	}
	if model.quickOpen {
		if model.uiKey(state, input.KeyEscape) {
			model.closeQuickOpen(world)
			return true
		}
		if model.uiKey(state, input.KeyEnter) {
			model.openQuickMatch(world, model.quickIndex)
			return true
		}
		if model.uiKey(state, input.KeyDown) {
			model.advanceQuickMatch(1)
			return true
		}
		if model.uiKey(state, input.KeyUp) {
			model.advanceQuickMatch(-1)
			return true
		}
		return false
	}
	// Native input controls own their history. Never apply their undo chord
	// to an open file or source-control editor behind the focused input.
	if world != nil {
		focused := world.FocusedControl()
		if field, ok := world.Get[engineui.TextField](focused); ok && field.Buffer == nil && focused != model.terminalView.control {
			for _, action := range [...]pencodeShortcutAction{pencodeShortcutUndo, pencodeShortcutRedo} {
				if model.commandMatches(pencodeShortcutDefinitions[action].id, state, goos) {
					return false
				}
			}
		}
	}
	if model.session != nil && model.session.connection != nil && model.session.connection.passwordRequest != nil {
		switch {
		case model.uiKey(state, input.KeyEscape):
			return model.connectionEvent("connection-password-cancel", "")
		case model.uiKey(state, input.KeyEnter):
			if !model.session.connection.passwordRequest.prompt.Confirm {
				return model.connectionEvent("connection-password-submit", "")
			}
		}
		return false
	}
	if model.session != nil && model.session.connection != nil && model.session.connection.open && model.session.connection.picker.open {
		switch {
		case model.uiKey(state, input.KeyEscape):
			return model.connectionEvent("connection-project-cancel", "")
		case model.uiKey(state, input.KeyEnter):
			if world != nil {
				if entity, ok := world.HTMLControl(model.surface, "connection-project-path"); ok {
					if field, ok := world.Get[engineui.TextField](entity); ok && field.Focused {
						return model.connectionEvent("connection-project-go", "")
					}
				}
			}
		}
		return false
	}
	if model.tabContext.open {
		model.languageUI.keysHandled = true
		return model.handleTabContextKeys(world, state)
	}
	if model.fileContext.open || model.fileContext.dialog != "" {
		model.languageUI.keysHandled = model.fileContext.open
		return model.handleFileContextKeys(world, state, goos) || model.handleActionShortcuts(world, state, goos)
	}
	if model.folderSearch.open {
		return model.folderSearchKeys(world, state)
	}
	if model.closing.action != pencodeCloseNone {
		if model.namingUntitled() && model.uiKey(state, input.KeyEnter) && pencodeControlFocused(world, model.surface, "save-as-path") {
			model.resolveClose(true)
			return true
		}
		if len(model.closing.targets) != 0 && model.uiKey(state, input.KeyEscape) {
			model.clearCloseRequest()
			return true
		}
		return false
	}
	if model.debugShortcut(world, state) {
		return true
	}
	if handled, changed := model.portsShortcut(world, state); handled {
		return changed
	}
	if handled, changed := model.terminalShortcut(world, state); handled {
		return changed
	}
	if handled, changed := model.sourceShortcut(world, state, goos); handled {
		return changed
	}
	if model.market != nil && model.market.open {
		return model.handleMarketplaceKeys(world, state)
	}
	if model.recentFilter.open && model.recentFilterKeys(world, state) {
		return true
	}
	if model.languageUI.contextOpen && model.handleLanguageKeys(world, state) {
		return true
	}
	if model.panelFindShortcut(world, state, goos) {
		return true
	}
	if model.findOpen {
		findFocused := model.findInputFocused(world)
		if option := model.searchOptionKey(state); option >= 0 && findFocused {
			toggleSearchOption(&model.findOptions, option)
			model.refreshFindMatches()
			model.findFromCaret(world)
			return true
		}
		if model.uiKey(state, input.KeyEscape) {
			model.closeFind(world)
			return true
		}
		if (model.uiKey(state, input.KeyEnter) || model.commandMatches("search-previous", state, goos) || model.commandMatches("search-replace-all", state, goos)) && findFocused {
			if pencodeControlFocused(world, model.surface, "replace-query") {
				model.replaceFindMatch(world, model.commandMatches("search-replace-all", state, goos))
				return true
			}
			step := 1
			if model.commandMatches("search-previous", state, goos) {
				step = -1
			}
			model.advanceFind(world, step)
			return true
		}
	}
	if model.canFind() {
		if model.commandMatches("find-previous", state, goos) {
			model.advanceFind(world, -1)
			return true
		}
		if model.commandMatches("find-next", state, goos) {
			model.advanceFind(world, 1)
			return true
		}
	}
	if model.settings.Bindings["folder-find"].matchesGlobal(world, state, goos) || model.settings.Bindings["folder-replace"].matchesGlobal(world, state, goos) {
		model.openFolderSearch(model.activeProjectState(), "", model.settings.Bindings["folder-replace"].matchesGlobal(world, state, goos))
		return true
	}
	if model.fileTreeShortcut(world, state, goos) || model.editorNavigationShortcut(world, state, goos) || model.editorClipboardShortcut(world, state, goos) {
		return true
	}
	if model.handleLanguageKeys(world, state) {
		return true
	}
	if model.bottom.active != pencodePanelClosed && model.commandMatches("panel-close", state, goos) {
		model.handleBottomPanelEvent(world, "panel-close", "")
		return true
	}
	if model.commandMatches("editor-indent", state, goos) || model.commandMatches("editor-outdent", state, goos) {
		if model.indentEditorSelection(world, model.commandMatches("editor-outdent", state, goos)) {
			model.languageUI.keysHandled = true
			return true
		}
	}
	for action, definition := range pencodeShortcutDefinitions {
		if model.settings.Bindings[definition.id].matchesGlobal(world, state, goos) {
			model.runShortcut(world, pencodeShortcutAction(action))
			return true
		}
	}
	return model.handleActionShortcuts(world, state, goos)
}

func samePencodeBinding(a, b pencodeKeybinding, goos string) bool {
	if a.Key != b.Key || a.Shift != b.Shift || a.Alt != b.Alt {
		return false
	}
	aControl := a.Control || a.Primary && goos != "darwin"
	bControl := b.Control || b.Primary && goos != "darwin"
	aSuper := a.Super || a.Primary && goos == "darwin"
	bSuper := b.Super || b.Primary && goos == "darwin"
	return aControl == bControl && aSuper == bSuper
}

func (model *workspaceModel) runShortcut(world *module.Content, action pencodeShortcutAction) {
	if model.closing.action != pencodeCloseNone {
		return
	}
	model.lastFileClick = 0
	switch action {
	case pencodeShortcutOpenFolder:
		model.chooseProject()
	case pencodeShortcutNewWindow:
		if model.session != nil && model.session.openWindow != nil {
			model.setWindowOpenError(model.session.OpenWindow(nil))
		}
	case pencodeShortcutNewUntitled:
		model.newUntitled()
	case pencodeShortcutSave:
		model.saveActiveFile()
		if model.namingUntitled() {
			markPencodeRootDirtyByModel(world, model)
			return
		}
		model.refreshRegion(world, pencodeRefreshSave)
	case pencodeShortcutUndo:
		model.undoActiveContent(world)
	case pencodeShortcutRedo:
		model.redoActiveContent(world)
	case pencodeShortcutFind:
		model.openFind(false)
	case pencodeShortcutReplace:
		model.openFind(true)
	case pencodeShortcutQuickOpen:
		model.openQuickOpen()
	case pencodeShortcutClose:
		if surface := model.actions.ui.editor; surface != nil {
			model.closeExtensionSurface(surface, "button", true)
			return
		}
		file := model.activeFile()
		if file == nil {
			return
		}
		model.closeTab(file.Path)
		setPencodeEditorValue(world, model.surface, model.activeContent())
	case pencodeShortcutNext:
		model.switchEditorTab(world, 1)
	case pencodeShortcutPrevious:
		model.switchEditorTab(world, -1)
	case pencodeShortcutSidebar:
		model.toggleSidebar()
	case pencodeShortcutZoomIn:
		model.setZoom(world, model.settings.Zoom+10)
	case pencodeShortcutZoomOut:
		model.setZoom(world, model.settings.Zoom-10)
	case pencodeShortcutZoomReset:
		model.setZoom(world, pencodeDefaultZoom)
	case pencodeShortcutSettings:
		model.settingsOpen = !model.settingsOpen
	}
}

func (model *workspaceModel) setZoom(world *module.Content, zoom int) {
	zoom = min(pencodeMaxZoom, max(pencodeMinZoom, zoom))
	if model.settings.Zoom == zoom {
		return
	}
	model.settings.Zoom = zoom
	model.refreshSettingsLabels()
	model.syncZoom(world)
	model.saveSettings()
}

func (model *workspaceModel) switchEditorTab(world *module.Content, step int) {
	active := pencodeEditorTab{project: model.activeProjectState(), path: model.activePath}
	if surface := model.actions.ui.editor; surface != nil {
		active = pencodeEditorTab{surface: surface}
	} else if source := model.sourceState().activeTab(); source != nil {
		active.path, active.source = "", source
	}
	left, next := model.editorTabNeighbors(active, true)
	if step < 0 {
		next = left
	}
	if next != active && next != (pencodeEditorTab{}) {
		model.selectEditorTab(next)
		setPencodeEditorValue(world, model.surface, model.activeContent())
	}
}
