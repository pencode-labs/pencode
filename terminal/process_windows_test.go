package terminal

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsShellSelection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("COMSPEC", "")
	if got := windowsShell(); got != "cmd.exe" {
		t.Fatalf("empty PATH directory: got %q", got)
	}
	comspec := filepath.Join(dir, "custom.exe")
	t.Setenv("COMSPEC", comspec)
	if got := windowsShell(); got != comspec {
		t.Fatalf("no PowerShell: got %q, want %q", got, comspec)
	}
	for _, name := range [...]string{"powershell.exe", "pwsh.exe"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if got := windowsShell(); got != path {
			t.Fatalf("after adding %s: got %q, want %q", name, got, path)
		}
	}
}
