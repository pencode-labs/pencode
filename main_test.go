package main

import (
	"os"
	"slices"
	"testing"

	"github.com/onix-engine/onix/project"
	"github.com/onix-engine/onix/project/compiler"
)

func TestPencodeModuleProject(t *testing.T) {
	compiled, err := compiler.CompileProject(os.DirFS("."), ".")
	if err != nil {
		t.Fatal(err)
	}
	if compiled.Spec.Entry != "main.json" || len(compiled.Scenes) != 2 || len(compiled.Mods) != 1 {
		t.Fatalf("unexpected compiled project: entry=%q scenes=%d mods=%d", compiled.Spec.Entry, len(compiled.Scenes), len(compiled.Mods))
	}
	// The editor rasterizes this SVG at 4x when it first paints a diagnostic.
	const wave = "assets/ui/squiggly.svg"
	mod := &compiled.Mods[0]
	if !slices.ContainsFunc(mod.Resources, func(r project.CompiledModResource) bool { return r.Path == wave }) {
		t.Fatal("compiled resources omit the diagnostic underline")
	}
	path, err := project.ResolveModResourcePath(mod.ID, wave)
	if err != nil {
		t.Fatal(err)
	}
	if engine := compiled.Spec.Engine; engine.TextureCompression && !slices.Contains(engine.TextureCompressionExcludes, path) {
		t.Fatal("release texture compression would replace the diagnostic underline SVG")
	}
}
