package connection

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/pencode-labs/pencode/internal/updater"
	"github.com/pencode-labs/pencode/remote"
)

func TestDefaultDialerUsesInstalledVersionForSSH(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "pencode")
	if runtime.GOOS == "darwin" {
		executable = filepath.Join(root, "Pencode.app", "Contents", "MacOS", "Pencode")
	}
	if err := os.MkdirAll(filepath.Dir(executable), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	versionPath := filepath.Join(root, updater.VersionFile)
	if runtime.GOOS == "darwin" {
		versionPath = filepath.Join(root, "Resources", updater.VersionFile)
		if err := os.MkdirAll(filepath.Dir(versionPath), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(versionPath, []byte("v1.2.3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dialer := DefaultDialer(executable, nil)
	if dialer.SSH.Version != "v1.2.3" || dialer.SSH.ServerDirectory != "" {
		t.Fatal("installed client must download its exact release", dialer.SSH)
	}
}

func TestProfilesPublicationAndInvalidData(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPDATA", config)
	t.Setenv("HOME", config)
	name := filepath.Join(t.TempDir(), "resources", "connection.json")
	profiles := []Profile{
		{Name: "开发机", SSH: remote.Target{Host: "devbox", Port: 2222, IdentityFile: "/keys/development"}, Directory: "~/中文 project"},
		{Name: "构建机", SSH: remote.Target{Host: "builder"}},
		{Name: "直连", WebSocket: remote.WebSocketTarget{Address: "wss://dev.example/ws", Token: "secret"}},
		{Name: "TCP", TCP: remote.TCPTarget{Address: "tcp://dev.example:9000", Token: "tcp-secret"}},
	}
	if err := SaveProfiles(name, profiles); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(name)
	if err != nil || bytes.Contains(data, []byte("secret")) || bytes.Contains(data, []byte(`"token":`)) {
		t.Fatal("profile contains plaintext credentials", err)
	}
	got, err := ReadProfiles(name)
	if err != nil || !slices.Equal(got, profiles) {
		t.Fatal("profiles did not round trip", err)
	}
	if info, err := os.Stat(name); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatal("connection profile permissions", info, err)
	}
	oversized := append([]Profile(nil), profiles...)
	oversized[0].Directory = strings.Repeat("a", 64<<10)
	if err := SaveProfiles(name, oversized); err == nil {
		t.Fatal("oversized publication was accepted")
	}
	got, err = ReadProfiles(name)
	if err != nil || !slices.Equal(got, profiles) {
		t.Fatal("rejected publication replaced the prior profiles", err)
	}
	for _, data := range []string{`{"connections":[{"ssh":{"host":"partial"}}`, strings.Repeat(" ", (64<<10)+1)} {
		if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadProfiles(name); err == nil || len(got) != 0 {
			t.Fatal("expected a read error without partial settings", err)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(name))
	if err != nil || len(entries) != 1 {
		t.Fatal("publication leaked temporary files", entries, err)
	}
}

func TestProfilesIgnorePlaintextTokens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connection.json")
	const data = `{"connections":[{"tcp":{"address":"tcp://dev.example:9000","token":"plaintext"}},{"websocket":{"address":"wss://dev.example/ws","token":"plaintext"}}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	profiles, err := ReadProfiles(path)
	want := []Profile{
		{TCP: remote.TCPTarget{Address: "tcp://dev.example:9000"}},
		{WebSocket: remote.WebSocketTarget{Address: "wss://dev.example/ws"}},
	}
	if err != nil || !slices.Equal(profiles, want) {
		t.Fatal("unexpected profiles after reading plaintext fields", err)
	}
	saved, err := os.ReadFile(path)
	if err != nil || string(saved) != data {
		t.Fatal("reading profiles modified the file", err)
	}
}

func TestProfilesVault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "browser-profiles")
	profiles := []Profile{{WebSocket: remote.WebSocketTarget{Address: "wss://dev.example/ws", Token: "browser-credential"}}}
	vault, _, err := UnlockProfiles(nil, "connection passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Save(path, profiles); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte("browser-credential")) || bytes.Contains(data, []byte("connection passphrase")) {
		t.Fatal("browser profile contains plaintext credentials", err)
	}
	if _, _, err := UnlockProfiles(data, "wrong passphrase"); err == nil {
		t.Fatal("incorrect passphrase unlocked browser connections")
	}
	reopened, got, err := UnlockProfiles(data, "connection passphrase")
	if err != nil || !slices.Equal(got, profiles) {
		t.Fatal("encrypted browser connections did not reload", err)
	}
	if err := reopened.Save(path, nil); err != nil {
		t.Fatal(err)
	}
	if err := vault.Save(path, profiles); err == nil {
		t.Fatal("stale vault overwrote the updated browser connections")
	}
}
