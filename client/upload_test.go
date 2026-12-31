package client

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pencode-labs/pencode/protocol"
)

func TestUploadDirectoryConflictMergeAndBinary(t *testing.T) {
	c, w := peer(t, nil)
	source := filepath.Join(t.TempDir(), "资料")
	dest := filepath.Join(w.Path, "target", "资料")
	for _, dir := range []string{filepath.Join(source, "empty"), dest} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	data := bytes.Repeat([]byte{0, 255, 1}, protocol.UploadChunk)
	for name, contents := range map[string][]byte{
		filepath.Join(source, "a.png"): data,
		filepath.Join(source, "b"):     nil,
		filepath.Join(dest, "a.png"):   []byte("before"),
		filepath.Join(dest, "keep"):    []byte("keep"),
	} {
		if err := os.WriteFile(name, contents, 0644); err != nil {
			t.Fatal(err)
		}
	}
	err := c.Upload(t.Context(), w.ID, source, "target", false, nil)
	var conflict *protocol.Error
	if !errors.As(err, &conflict) || conflict.Code != protocol.Conflict {
		t.Fatalf("missing conflict: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "a.png")); string(got) != "before" {
		t.Fatal("changed destination before confirmation")
	}
	if err := c.Upload(t.Context(), w.ID, source, "target", true, nil); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]byte{"a.png": data, "b": nil, "keep": []byte("keep")} {
		if got, err := os.ReadFile(filepath.Join(dest, name)); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: got %d bytes, %v", name, len(got), err)
		}
	}
	if info, err := os.Stat(filepath.Join(dest, "empty")); err != nil || !info.IsDir() {
		t.Fatal("missing empty folder", err)
	}
}

func TestUploadAbortsPartialFileAndRejectsUnsafeEntries(t *testing.T) {
	c, w := peer(t, nil)
	upload := func(write func(*Upload) error) error {
		return c.Upload(t.Context(), w.ID, "item", "", true, write)
	}
	err := upload(func(u *Upload) error {
		return u.Add("", 0644, protocol.UploadChunk+1, strings.NewReader(strings.Repeat("x", protocol.UploadChunk)))
	})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	for _, name := range []string{"../escape", "/absolute", "a\\b"} {
		err := upload(func(u *Upload) error {
			if err := u.Add("", fs.ModeDir|0755, 0, nil); err != nil {
				return err
			}
			return u.Add(name, 0644, 0, nil)
		})
		if err == nil {
			t.Fatalf("accepted path %q", name)
		}
	}
	if entries, err := os.ReadDir(w.Path); err != nil || len(entries) != 0 {
		t.Fatalf("left partial files: %v %v", entries, err)
	}
	if err := upload(func(u *Upload) error { return u.Add("", 0644, 0, nil) }); err != nil {
		t.Fatal("aborted upload blocked next upload", err)
	}
}

func TestUploadRejectsSymlinks(t *testing.T) {
	c, w := peer(t, nil)
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Skip(err)
	}
	for _, source := range []string{dir, link} {
		if err := c.Upload(t.Context(), w.ID, source, "", false, nil); err == nil {
			t.Fatalf("accepted %q", source)
		}
	}
}

func TestUploadAttachmentLifetime(t *testing.T) {
	c, w := peer(t, nil)
	data := bytes.Repeat([]byte{0, 255, 1}, protocol.UploadChunk)
	upload := func() string {
		t.Helper()
		path, err := c.UploadAttachment(t.Context(), w.ID, "演示 视频.mp4", func(u *Upload) error {
			return u.Add("", 0644, int64(len(data)), bytes.NewReader(data))
		})
		if err != nil || !filepath.IsAbs(path) || filepath.Base(path) != "演示 视频.mp4" || strings.HasPrefix(path, w.Path+string(filepath.Separator)) {
			t.Fatalf("attachment path %q: %v", path, err)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
			t.Fatalf("video bytes: %d, %v", len(got), err)
		}
		return path
	}
	a, b := upload(), upload()
	if a == b {
		t.Fatal("duplicate names overwrote an earlier attachment")
	}
	if err := c.CloseWorkspace(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{a, b} {
		if _, err := os.Stat(filepath.Dir(file)); !os.IsNotExist(err) {
			t.Fatal("leaked attachment directory", err)
		}
	}
}
