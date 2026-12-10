package vscodetheme

import (
	"testing"
	"testing/fstest"

	"github.com/onix-engine/onix/syntax"
)

func TestThemeIncludesAndTokenOverrides(t *testing.T) {
	files := fstest.MapFS{
		"parts/base.json": {Data: []byte(`{
			"colors":{"editor.foreground":"#123","icon.foreground":"#abc","editorError.foreground":"#456"},
			"tokenColors":[{"settings":{"foreground":"#789","fontStyle":"bold"}}]
		}`)},
		"theme.jsonc": {Data: []byte(`{
			// Override both typed and application-specific colors.
			"include":"parts/base.json",
			"colors":{"icon.foreground":"#0000","editorError.foreground":"#abce"},
			"tokenColors":[{"scope":["source.go keyword - string, comment"],"settings":{"fontStyle":""}},],
		}`)},
	}
	theme, err := Load(files, "theme.jsonc")
	if err != nil {
		t.Fatal(err)
	}
	if theme.Name != "theme" || theme.EditorForeground().Hex() != "#112233" {
		t.Fatalf("theme %q has editor foreground %v", theme.Name, theme.EditorForeground())
	}
	if color, ok := LookupColor(&theme.Colors, "icon.foreground"); !ok || color != (syntax.Color{}) {
		t.Fatalf("transparent icon override = %v, %v", color, ok)
	}
	if color, ok := theme.Colors.CustomColor("editorError.foreground"); !ok || color.Hex() != "#aabbccee" {
		t.Fatalf("custom color override = %v, %v", color, ok)
	}
	for _, test := range []struct {
		scopes []string
		font   syntax.FontStyle
	}{
		{[]string{"source.go", "keyword.control"}, 0},
		{[]string{"source.go", "string", "keyword.control"}, syntax.Bold},
		{[]string{"source.js", "keyword.control"}, syntax.Bold},
		{[]string{"comment.line"}, 0},
	} {
		if got := theme.Resolve(test.scopes...); got.FontStyle != test.font || got.Foreground.Hex() != "#778899" {
			t.Fatalf("scopes %v resolved to %+v", test.scopes, got)
		}
	}
}

func TestRejectThemeIncludeCycle(t *testing.T) {
	files := fstest.MapFS{
		"a.json":       {Data: []byte(`{"include":"parts/b.json"}`)},
		"parts/b.json": {Data: []byte(`{"include":"../a.json"}`)},
	}
	if _, err := Load(files, "a.json"); err == nil {
		t.Fatal("accepted cyclic theme includes")
	}
}
