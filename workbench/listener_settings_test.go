package workbench

import (
	"net"
	"strconv"
	"testing"

	"github.com/onix-engine/onix/input"
	engineui "github.com/onix-engine/onix/ui"
	"github.com/pencode-labs/pencode/internal/remotelisten"
)

func TestRemoteListenerSettings(t *testing.T) {
	app, model, _, state := languageInteractionFixture(t)
	directory := t.TempDir()
	listeners := remotelisten.Open(directory)
	t.Cleanup(listeners.Close)
	model.session.SetRemoteListeners(listeners)
	model.settingsOpen = true
	markPencodeRootDirtyByModel(model.fontResources, model)
	languageInteractionStep(t, app)
	click := func(ref string) { t.Helper(); editorContextClick(t, app, model, state, ref) }
	setPort := func(ref, value string) {
		t.Helper()
		click(ref)
		target, ok := model.fontResources.HTMLControl(model.surface, ref)
		field := model.fontResources.Mut[engineui.TextField](target)
		if !ok || field == nil || !field.Focused {
			t.Fatalf("port field %s is not focused", ref)
		}
		field.Anchor, field.Caret = 0, len(field.Value)
		state.Enqueue(input.Event{Kind: input.EventTextInput, Text: value})
		languageInteractionStep(t, app)
	}
	click("settings-remote-nav")
	setPort("remote-websocket-port", "9171")
	state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyEnter})
	state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyEnter})
	languageInteractionStep(t, app)
	if listeners.Settings().WebSocket.Port != 9171 {
		t.Fatal("Enter did not save the WebSocket port")
	}
	setPort("remote-tcp-port", "9172")
	click("settings-appearance-nav")
	restored := remotelisten.Open(directory)
	t.Cleanup(restored.Close)
	saved := restored.Settings()
	if saved.WebSocket.Port != 9171 || saved.TCP.Port != 9172 || saved.WebSocket.Enabled || saved.TCP.Enabled {
		t.Fatalf("reopening settings did not restore both disabled listener ports: %+v", saved)
	}

	click("settings-remote-nav")
	click("remote-tcp-enabled")
	if page := model.listenerSettings; page == nil || !page.enabled[remotelisten.TCP] {
		t.Fatal("TCP switch did not update the settings form")
	}
	setPort("remote-tcp-port", "65536")
	click("remote-listeners-save")
	if listeners.Settings().TCP.Enabled || model.settingsFeedback == "" {
		t.Fatal("invalid port was applied")
	}
	socket, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	port := socket.Addr().(*net.TCPAddr).Port
	socket.Close()
	setPort("remote-tcp-port", strconv.Itoa(port))
	click("remote-listeners-save")
	if active, err := listeners.Status(remotelisten.TCP); !active || err != nil || listeners.Settings().TCP.Port != uint16(port) {
		t.Fatalf("TCP listener did not start on %d: %v", port, err)
	}
	var copied string
	state.SetClipboard(testClipboardWriter(&copied), nil)
	click("remote-listeners-copy-token")
	if copied == "" || copied != listeners.Token() {
		t.Fatal("copy button did not copy the connection token")
	}
	click("remote-tcp-enabled")
	click("remote-listeners-save")
	if active, _ := listeners.Status(remotelisten.TCP); active {
		t.Fatal("TCP listener did not stop")
	}
}
