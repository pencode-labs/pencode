package workbench

import (
	"runtime"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	engineui "github.com/onix-engine/onix/ui"
)

var pencodeEditorClipboardCommands = [...]struct{ id, ref string }{
	{"editor-cut", "editor-context-cut"}, {"editor-copy", "editor-context-copy"},
	{"editor-paste", "editor-context-paste"}, {"editor-select-all", "editor-context-select-all"},
}

func (m *workspaceModel) editorClipboardShortcut(world *module.Content, state *input.State, goos string) bool {
	if world == nil || !m.textEditorActive() || m.settingsOpen || m.quickOpen {
		return false
	}
	field, ok := world.Get[engineui.TextField](m.editor.control)
	if !ok || !field.Focused {
		return false
	}
	for _, command := range pencodeEditorClipboardCommands {
		if !m.commandMatches(command.id, state, goos) {
			continue
		}
		ui := &m.languageUI
		if !ui.contextOpen {
			ui.contextOpen, ui.contextFile, ui.contextContent = true, m.activeFile(), m.activeSnapshot()
			ui.contextCaret, ui.contextAnchor = field.Caret, field.Anchor
		}
		m.runEditorContextEdit(world, command.ref)
		ui.keysHandled = true
		return true
	}
	return false
}

// The editor's native input layer must not execute the old hardcoded clipboard
// and indentation chords after the user replaces or clears their mappings.
func (m *workspaceModel) editorKeyHandled(state *input.State) bool {
	if m.languageUI.keysHandled {
		return true
	}
	if state.Composing() {
		return false
	}
	if m.jumpPagedDocument(state, runtime.GOOS) || m.moveAcrossFold(state) {
		return true
	}
	for _, key := range [...]input.KeyCode{input.KeyA, input.KeyC, input.KeyV, input.KeyX} {
		if state.KeyPressed(key) && state.KeyModifiers(key)&(input.ModifierControl|input.ModifierSuper) != 0 {
			return true
		}
	}
	if state.KeyPressed(input.KeyTab) && state.KeyModifiers(input.KeyTab)&(input.ModifierControl|input.ModifierSuper|input.ModifierAlt) == 0 {
		return !m.commandMatches("editor-indent", state, runtime.GOOS) && !m.commandMatches("editor-outdent", state, runtime.GOOS)
	}
	return m.indentEditorNewlines(state)
}
