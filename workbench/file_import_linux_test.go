package workbench

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestFileContextPasteExternalFilesAndFolders(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	p := m.activeProjectState()
	resourceTestWrite(t, p, "target/keep.txt", "keep")
	m.startProjectScan(p, treeScanDisk)
	waitPencodeProjectScan(t, p, func() { languageInteractionStep(t, app) })
	source := &pencodeProject{Path: t.TempDir()}
	resourceTestWrite(t, source, "中文 file.txt", "file")
	resourceTestWrite(t, source, "dir/nested/file.txt", "nested")
	uri := func(name string) string {
		return (&url.URL{Scheme: "file", Path: filepath.Join(source.Path, name)}).String()
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("FILES", uri("中文 file.txt")+"\r\n"+uri("dir")+"/\r\n")
	const script = `#!/bin/sh
for format do :; done
[ "$format" = "$FORMAT" ] || exit 1
if [ "$format" = x-special/gnome-copied-files ]; then echo copy; fi
printf '%s' "$FILES"
`
	for _, tool := range []string{"xclip", "wl-paste"} {
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ tool, display, format, destination string }{
		{"xclip", "", "text/uri-list", ""},
		{"wl-paste", "wayland-0", "x-special/gnome-copied-files", "target"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			t.Setenv("WAYLAND_DISPLAY", tc.display)
			t.Setenv("FORMAT", tc.format)
			ref := treeRowID(p.Path)
			if tc.destination != "" {
				ref = m.projectTreeRowID(p, tc.destination)
			}
			fileContextRightClick(t, app, m, state, ref)
			if !m.fileContextEnabled("file-context-paste") || m.fileContext.path != tc.destination {
				t.Fatalf("paste not available at %q: %+v", tc.destination, m.fileContext)
			}
			editorContextClick(t, app, m, state, "file-context-paste")
			if err := awaitFileIO(t, m); err != nil {
				t.Fatal(err)
			}
			waitPencodeProjectScan(t, p, func() { languageInteractionStep(t, app) })
			for name, want := range map[string]string{"中文 file.txt": "file", "dir/nested/file.txt": "nested"} {
				filename := filepath.Join(p.Path, tc.destination, name)
				if data, err := os.ReadFile(filename); err != nil || string(data) != want {
					t.Fatalf("paste %s: %q, %v", filename, data, err)
				}
			}
		})
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("FORMAT", "text/uri-list")
	t.Setenv("FILES", uri("dir/nested/file.txt"))
	editorContextClick(t, app, m, state, treeRowID(p.Path))
	if !m.handleShortcutKeys(m.fontResources, keymapState(pencodeBindingChord("Primary+V"), "linux"), "linux") {
		t.Fatal("root did not receive paste")
	}
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(p.Path, "file.txt")); err != nil || string(data) != "nested" {
		t.Fatalf("keyboard paste did not use the root: %q, %v", data, err)
	}
}
