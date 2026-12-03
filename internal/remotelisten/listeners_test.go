package remotelisten

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/connection"
	"github.com/pencode-labs/pencode/remote"
)

func TestListenersApplyAndRestore(t *testing.T) {
	directory, workspace := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", directory)
	t.Setenv("APPDATA", directory)
	t.Setenv("HOME", directory)
	controller := Open(directory)
	defer controller.Close()
	webSocket, tcp, occupied := reservePort(t), reservePort(t), reservePort(t)
	settings := Settings{
		WebSocket: ListenerSettings{Port: uint16(webSocket.Addr().(*net.TCPAddr).Port), Enabled: true},
		TCP:       ListenerSettings{Port: uint16(tcp.Addr().(*net.TCPAddr).Port), Enabled: true},
	}
	webSocket.Close()
	tcp.Close()
	if err := controller.Apply(settings); err != nil {
		t.Fatal(err)
	}
	token := controller.Token()
	data, err := os.ReadFile(controller.path)
	if err != nil || bytes.Contains(data, []byte(token)) {
		t.Fatal("listener persisted its token in plaintext", err)
	}
	profiles := [2]connection.Profile{
		{WebSocket: remote.WebSocketTarget{Address: fmt.Sprintf("ws://127.0.0.1:%d/ws", settings.WebSocket.Port), Token: token}},
		{TCP: remote.TCPTarget{Address: fmt.Sprintf("tcp://127.0.0.1:%d", settings.TCP.Port), Token: token}},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var dialer connection.Dialer
	connect := func(kind int) *client.Client {
		t.Helper()
		backend, err := dialer.Dial(ctx, profiles[kind], nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { backend.Close() })
		if _, err := backend.OpenWorkspace(ctx, workspace); err != nil {
			t.Fatal(err)
		}
		return backend
	}
	connect(WebSocket)
	tcpBackend := connect(TCP)
	rejected := profiles[TCP]
	rejected.TCP.Token = "incorrect-token"
	if backend, err := dialer.Dial(ctx, rejected, nil); err == nil {
		backend.Close()
		t.Fatal("TCP accepted an incorrect token")
	}

	conflict := settings
	conflict.TCP.Port = uint16(occupied.Addr().(*net.TCPAddr).Port)
	if err := controller.Apply(conflict); err == nil || controller.Settings() != settings {
		t.Fatal("port conflict replaced the saved configuration")
	}
	if _, err := tcpBackend.OpenWorkspace(ctx, workspace); err != nil {
		t.Fatalf("port conflict interrupted the active TCP session: %v", err)
	}
	occupied.Close()
	if err := controller.Apply(conflict); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tcpBackend.Done():
	case <-ctx.Done():
		t.Fatal("changing the TCP port left the old session open")
	}
	profiles[TCP].TCP.Address = fmt.Sprintf("tcp://127.0.0.1:%d", conflict.TCP.Port)
	connect(TCP)
	conflict.WebSocket.Enabled = false
	if err := controller.Apply(conflict); err != nil {
		t.Fatal(err)
	}
	if active, _ := controller.Status(WebSocket); active {
		t.Fatal("WebSocket still listening")
	}
	connect(TCP)

	controller.Close()
	restored := Open(directory)
	defer restored.Close()
	if restored.Settings() != conflict || restored.Token() != token {
		t.Fatal("listener configuration was not restored")
	}
	connect(TCP)
	if active, _ := restored.Status(WebSocket); active {
		t.Fatal("disabled WebSocket listener restarted")
	}
}

func TestDisabledPortPersistsWhileOtherListenerCannotBind(t *testing.T) {
	occupied := reservePort(t)
	directory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", directory)
	t.Setenv("APPDATA", directory)
	t.Setenv("HOME", directory)
	initial := Settings{
		WebSocket: ListenerSettings{Port: 8080},
		TCP:       ListenerSettings{Port: uint16(occupied.Addr().(*net.TCPAddr).Port), Enabled: true},
	}
	controller := Open(directory)
	if err := save(controller.path, initial, "test-token"); err != nil {
		t.Fatal(err)
	}
	controller = Open(directory)
	defer controller.Close()
	if active, err := controller.Status(TCP); active || err == nil {
		t.Fatal("expected the saved TCP listener to fail to bind")
	}

	updated := initial
	updated.WebSocket.Port = 9171
	if err := controller.Apply(updated); err != nil {
		t.Fatal(err)
	}
	restored := Open(directory)
	defer restored.Close()
	if restored.Settings() != updated {
		t.Fatalf("reopened listener settings = %+v, want %+v", restored.Settings(), updated)
	}
}

func TestListenerRequiresEncryptedTokenOnRestore(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "remote-listeners.json")
	const data = `{"tcp":{"enabled":true,"port":8081},"token":"plaintext"}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	c := Open(directory)
	defer c.Close()
	if active, _ := c.Status(TCP); active || c.Token() != "" || c.LoadError() == nil {
		t.Fatal("restored listener accepted a plaintext token")
	}
	saved, err := os.ReadFile(path)
	if err != nil || string(saved) != data {
		t.Fatal("restoring listeners modified the file", err)
	}
}

func reservePort(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener
}
