package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"slices"

	"github.com/onix-engine/onix/resource"
)

// Dynamic image paths aren't visible to the asset collector. Check the same
// package the app mounts, including the absence of retired icons.
func verifyPackagedIcons(project, directory string) error {
	packed, err := resource.OpenBasePackage(directory)
	if err != nil {
		return err
	}
	defer packed.Close()
	return compareIcons(os.DirFS(project), packed)
}

func compareIcons(source, packed fs.FS) error {
	for _, dir := range []string{"resources/icons", "resources/workbench/assets/icons", "resources/workbench/assets/marketplace"} {
		pattern := dir + "/*.svg"
		want, err := fs.Glob(source, pattern)
		if err != nil {
			return err
		}
		got, err := fs.Glob(packed, pattern)
		if err != nil {
			return err
		}
		if len(want) == 0 || !slices.Equal(want, got) {
			return fmt.Errorf("packaged icons differ in %s (%d source, %d packaged)", dir, len(want), len(got))
		}
		for _, name := range want {
			data, err := fs.ReadFile(source, name)
			if err != nil {
				return err
			}
			icon, err := fs.ReadFile(packed, name)
			if err != nil {
				return err
			}
			if !bytes.Equal(data, icon) {
				return fmt.Errorf("packaged SVG differs from source: %s", name)
			}
		}
		fmt.Fprintf(os.Stderr, "Verified SVG icons in %s (%d)\n", dir, len(want))
	}
	return nil
}
