package server

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/pencode-labs/pencode/internal/languagetool"
)

func rustAnalyzerBinary() string {
	if runtime.GOOS == "windows" {
		return languagetool.RustAnalyzer + ".exe"
	}
	return languagetool.RustAnalyzer
}

func installRustAnalyzer(ctx context.Context, build, repository string) error {
	var arch string
	switch runtime.GOARCH {
	case "amd64":
		arch = "x86_64"
	case "arm64":
		arch = "aarch64"
	}
	var target string
	switch runtime.GOOS {
	case "linux":
		target = "-unknown-linux-gnu.gz"
	case "darwin":
		target = "-apple-darwin.gz"
	case "windows":
		target = "-pc-windows-msvc.zip"
	}
	if arch == "" || target == "" {
		return fmt.Errorf("no managed rust-analyzer release for %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	body, err := getToolAsset(ctx, "https://github.com/"+repository+"/releases/latest/download/rust-analyzer-"+arch+target)
	if err != nil {
		return err
	}
	defer body.Close()
	name := rustAnalyzerBinary()
	const maxSize = 128 << 20
	var binary io.ReadCloser
	if runtime.GOOS == "windows" {
		data, err := io.ReadAll(io.LimitReader(body, maxSize+1))
		if err != nil {
			return err
		}
		if len(data) > maxSize {
			return fmt.Errorf("rust-analyzer ZIP exceeds 128 MiB")
		}
		archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return err
		}
		binary, err = archive.Open(name)
		if err != nil {
			return err
		}
	} else {
		binary, err = gzip.NewReader(body)
		if err != nil {
			return err
		}
	}
	defer binary.Close()
	file, err := os.OpenFile(filepath.Join(build, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	size, err := io.Copy(file, io.LimitReader(binary, maxSize+1))
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if size == 0 || size > maxSize {
		return fmt.Errorf("invalid rust-analyzer binary size: %d", size)
	}
	return closeErr
}
