package clipboard

import (
	"context"
	"os"
	"os/exec"
	"time"
)

func HasFiles() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	files, _ := ReadFiles(ctx)
	return len(files) != 0
}

func ReadFiles(ctx context.Context) ([]string, error) {
	tool := "xclip"
	args := []string{"-selection", "clipboard", "-out", "-target", ""}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		tool = "wl-paste"
		args = []string{"--no-newline", "--type", ""}
	}
	path, err := exec.LookPath(tool)
	if err != nil {
		return nil, err
	}
	// GNOME's file list prefixes the same URIs with a copy or cut line.
	// Both are imports, so the sources always stay in place.
	for _, format := range [...]string{"text/uri-list", "x-special/gnome-copied-files"} {
		args[len(args)-1] = format
		data, err := clipboardCommand(ctx, path, args...)
		if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 && ctx.Err() == nil {
			continue
		}
		if err != nil {
			return nil, err
		}
		if files := fileURIs(string(data)); len(files) != 0 {
			return files, nil
		}
	}
	return nil, nil
}
