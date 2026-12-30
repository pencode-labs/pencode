package extensionhost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/pencode-labs/pencode/protocol"
)

func TestManifestIconResource(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "fixture")
	resources := filepath.Join(root, "resources")
	if err := os.MkdirAll(resources, 0755); err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{ID: "fixture", Entry: "bin/fixture", Disabled: true}
	const logo = `<svg width="24" height="24"/>`
	for name, data := range map[string][]byte{"resources/icon.svg": []byte(logo), "resources/large.svg": make([]byte, protocol.MaxExtensionIconBytes+1), "other.svg": []byte(logo)} {
		if err := os.WriteFile(filepath.Join(root, name), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"", "other.svg", "resources/../other.svg", "resources/missing.svg", "resources/large.svg", "resources/icon.svg"} {
		manifest.Icon = path
		raw, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(resources, "extension.json"), raw, 0644); err != nil {
			t.Fatal(err)
		}
		items, err := List(dir)
		if err != nil || len(items) != 1 || items[0].Problem != "" || items[0].Icon != path {
			t.Fatalf("list with icon %q: %+v %v", path, items, err)
		}
		want := ""
		if path == "resources/icon.svg" {
			want = logo
		}
		if string(items[0].IconSVG) != want {
			t.Errorf("unexpected icon for %q", path)
		}
	}
	item, err := SetDisabled(t.Context(), dir, "fixture", false)
	if err != nil || item.Disabled || string(item.IconSVG) != logo {
		t.Fatal("enabling lost logo", err)
	}
}
