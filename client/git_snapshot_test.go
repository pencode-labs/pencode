package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGitSnapshotLifetime(t *testing.T) {
	c, w := peer(t, nil)
	ctx := t.Context()
	git := func(args ...string) string {
		t.Helper()
		out, err := c.Git(ctx, w.Path, args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	const name = "src/hello world.go"
	if err := os.Mkdir(filepath.Join(w.Path, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string]string{name: "package old\n", ".gitattributes": "src/* export-ignore\n", "binary": "a\x00b"} {
		if err := os.WriteFile(filepath.Join(w.Path, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "base")
	rev := git("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(w.Path, name), []byte("package dirty\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.CloseGitSnapshot(ctx, w.Path); err == nil {
		t.Fatal("ordinary workspace accepted as a disposable snapshot")
	}
	if _, err := c.OpenGitSnapshot(ctx, w.Path, "HEAD"); err == nil {
		t.Fatal("snapshot must be pinned to an object ID")
	}
	open := func() string {
		t.Helper()
		dir, err := c.OpenGitSnapshot(ctx, w.Path, rev)
		if err != nil {
			t.Fatal(err)
		}
		if data, err := c.WorkFile(ctx, dir, name); err != nil || string(data) != "package old\n" {
			t.Fatalf("snapshot content %q: %v", data, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "binary")); !os.IsNotExist(err) {
			t.Fatal("binary copied into analysis tree")
		}
		return dir
	}
	first, second := open(), open()
	if err := c.CloseGitSnapshot(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("analysis tree retained after release")
	}
	if err := c.CloseWorkspace(ctx, w.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WorkFile(ctx, second, name); err == nil {
		t.Fatal("workspace close did not revoke snapshot access")
	}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		if _, err := os.Stat(second); os.IsNotExist(err) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("workspace close did not clean up snapshot")
}
