// Package updater locates installed releases and runs the native update helper.
package updater

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const VersionFile = "pencode-version"

func Installation(executable string) (root, version string, err error) {
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return "", "", err
	}
	dir := filepath.Dir(executable)
	versionPath := VersionFile
	if runtime.GOOS == "darwin" {
		versionPath = filepath.Join("Resources", VersionFile)
	}
	for range 5 {
		data, readErr := os.ReadFile(filepath.Join(dir, versionPath))
		if readErr == nil {
			return dir, strings.TrimSpace(string(data)), nil
		}
		dir = filepath.Dir(dir)
	}
	return "", "dev", errors.New("当前不是支持自动更新的发行包，请先安装新版发行包")
}

// InstallerExtension returns the native installer suffix for a desktop platform.
func InstallerExtension(platform string) string {
	switch platform {
	case "windows":
		return ".exe"
	case "darwin":
		return ".pkg"
	default:
		return ".deb"
	}
}
