package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/onix-engine/onix/editor"
	"github.com/onix-engine/onix/images/svg"
	"github.com/onix-engine/onix/render"
	buildversion "github.com/pencode-labs/pencode/internal/version"
)

func releaseWeb(output, version string) error {
	if !buildversion.Valid(version) {
		return fmt.Errorf("invalid release version %q", version)
	}
	brotli, err := exec.LookPath("brotli")
	if err != nil {
		return fmt.Errorf("browser release requires brotli: %w", err)
	}
	project, err := os.Getwd()
	if err != nil {
		return err
	}
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return fmt.Errorf("resolve the Go toolchain: %w", err)
	}
	goRoot := string(bytes.TrimSpace(goroot))
	runtimeJS, err := os.ReadFile(filepath.Join(goRoot, "lib", "wasm", "wasm_exec.js"))
	if err != nil {
		return err
	}
	wasm, err := editor.BuildProject(editor.BuildOptions{
		ProjectDir: project, Platform: editor.BuildPlatformWeb, Mode: editor.BuildModeRelease,
		AppName: "Pencode", WebTitle: "Pencode", Backend: render.BackendWebGL,
		Progress: func(p editor.BuildProgress) { fmt.Fprintln(os.Stderr, p.Message) },
	})
	if err != nil {
		return err
	}
	web := filepath.Dir(filepath.Dir(wasm))
	if err := verifyPackagedIcons(project, filepath.Join(web, "resources")); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(web, "runtime", "wasm_exec.js"), runtimeJS, 0o644); err != nil {
		return err
	}
	webAssets := filepath.Join(project, "packaging", "web")
	if err := writeWebManifest(webAssets, web); err != nil {
		return err
	}
	fontLoader, err := os.ReadFile(filepath.Join(webAssets, "fonts.js"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(web, "runtime", "fonts.js"), fontLoader, 0o644); err != nil {
		return err
	}
	if err := os.CopyFS(filepath.Join(web, "fonts"), os.DirFS(filepath.Join(webAssets, "fonts"))); err != nil {
		return fmt.Errorf("package browser font: %w", err)
	}
	// Serve ordinary WASM from static hosts without a custom Content-Encoding rule.
	raw := filepath.Join(web, "resources", "main.wasm")
	if data, err := exec.Command(brotli, "-d", "-o", raw, wasm).CombinedOutput(); err != nil {
		return fmt.Errorf("decompress the WASM release: %w\n%s", err, data)
	}
	if err := os.Remove(wasm); err != nil {
		return err
	}
	index := filepath.Join(web, "index.html")
	page, err := os.ReadFile(index)
	if err != nil {
		return err
	}
	compressedPath := []byte("resources/main.wasm.br")
	runtimeTag := []byte(`<script src="runtime/wasm_exec.js"></script>`)
	loadResources := []byte("loadResources(),")
	if !bytes.Contains(page, compressedPath) || !bytes.Contains(page, runtimeTag) || !bytes.Contains(page, loadResources) {
		return errors.New("Onix browser entry point is missing a required loader element")
	}
	page = bytes.ReplaceAll(page, compressedPath, []byte("resources/main.wasm"))
	page = bytes.Replace(page, runtimeTag, []byte(`<script src="runtime/wasm_exec.js"></script><script src="runtime/fonts.js"></script>`), 1)
	page = bytes.Replace(page, loadResources, []byte("Promise.all([loadResources(), loadBrowserFont()]),"), 1)
	if err := os.WriteFile(index, page, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(web, "pencode-version"), []byte(version+"\n"), 0o644); err != nil {
		return err
	}
	for _, license := range [][2]string{
		{"LICENSE", "LICENSE"},
		{"../onix/LICENSE", "ONIX-LICENSE.txt"},
		{filepath.Join(goRoot, "LICENSE"), "GO-LICENSE.txt"},
		{"resources/workbench/assets/icons/CODICONS-LICENSE.txt", "CODICONS-LICENSE.txt"},
		{"resources/workbench/assets/icons/LUCIDE-LICENSE.txt", "LUCIDE-LICENSE.txt"},
	} {
		data, err := os.ReadFile(license[0])
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(web, license[1]), data, 0o644); err != nil {
			return err
		}
	}
	output, err = filepath.Abs(output)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(output, ".pencode-web-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0o644); err != nil {
		_ = file.Close()
		return err
	}
	archive := zip.NewWriter(file)
	if err := errors.Join(archive.AddFS(os.DirFS(web)), archive.Close(), file.Close()); err != nil {
		return err
	}
	destination := filepath.Join(output, "pencode-"+version+"-web-wasm.zip")
	if err := os.Rename(file.Name(), destination); err != nil {
		return err
	}
	return finishRelease(destination)
}

// Keep the install URL relative to the deployment directory, including Pages
// sites hosted under /pencode/. Use the same vector artwork as the favicon.
func writeWebManifest(assets, web string) error {
	data, err := os.ReadFile(filepath.Join(web, "icon.svg"))
	if err != nil {
		return err
	}
	icon, err := svg.Decode(bytes.NewReader(data))
	if err != nil {
		return err
	}
	for _, size := range [...]int{192, 512} {
		raster, err := icon.Rasterize(size, size)
		if err != nil {
			return err
		}
		file, err := os.Create(filepath.Join(web, fmt.Sprintf("icon-%d.png", size)))
		if err != nil {
			return err
		}
		if err := errors.Join(png.Encode(file, raster), file.Close()); err != nil {
			return err
		}
	}
	manifest, err := os.ReadFile(filepath.Join(assets, "manifest.webmanifest"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(web, "manifest.webmanifest"), manifest, 0644)
}
