package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/pencode-labs/pencode/protocol"
)

type gitRebasePaths struct {
	marker os.FileInfo
	merge  string
	apply  string
}

func (s *services) gitRebasing(ctx context.Context, root string, e *protocol.Encoder) error {
	// Gitfiles can be replaced when a linked worktree or submodule moves.
	// Subdirectories without a local marker always use Git's discovery.
	var marker os.FileInfo
	if os.Getenv("GIT_DIR") == "" {
		marker, _ = os.Stat(filepath.Join(root, ".git"))
	}
	s.mu.Lock()
	paths := s.rebasePaths[root]
	s.mu.Unlock()
	if marker == nil || paths.marker == nil || !os.SameFile(marker, paths.marker) ||
		marker.Size() != paths.marker.Size() || !marker.ModTime().Equal(paths.marker.ModTime()) {
		data, err := command(ctx, root, []string{"rev-parse", "--absolute-git-dir"})
		if err != nil {
			return err
		}
		dir := strings.TrimSuffix(string(data), "\n")
		paths = gitRebasePaths{marker: marker, merge: filepath.Join(dir, "rebase-merge"), apply: filepath.Join(dir, "rebase-apply")}
		if marker != nil {
			s.mu.Lock()
			if s.roots[root] {
				if s.rebasePaths == nil {
					s.rebasePaths = make(map[string]gitRebasePaths)
				}
				s.rebasePaths[root] = paths
			}
			s.mu.Unlock()
		}
	}
	for _, name := range [...]string{paths.merge, paths.apply} {
		info, err := os.Stat(name)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && info.IsDir() {
			e.U32(1)
			return nil
		}
	}
	e.U32(0)
	return nil
}
