package server

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pencode-labs/pencode/protocol"
)

// A private source tree lets language servers discover unchanged callers at
// this revision without checking out a branch or changing the user's index.
func (s *services) openGitSnapshot(ctx context.Context, root, revision string, e *protocol.Encoder) error {
	if len(revision) != 40 && len(revision) != 64 {
		return protocol.ErrProtocol
	}
	var hash [32]byte
	if _, err := hex.Decode(hash[:], []byte(revision)); err != nil {
		return protocol.ErrProtocol
	}
	dir, err := os.MkdirTemp("", "pencode-graph-")
	if err != nil {
		return err
	}
	if err = exportGitSources(ctx, root, revision, dir); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	s.mu.Lock()
	if !s.roots[root] || ctx.Err() != nil || s.ctx.Err() != nil {
		s.mu.Unlock()
		_ = os.RemoveAll(dir)
		return context.Canceled
	}
	if s.snapshots == nil {
		s.snapshots = make(map[string]string)
	}
	s.snapshots[dir], s.roots[dir] = root, true
	s.mu.Unlock()
	e.String(dir)
	return nil
}

// Read raw blobs in bounded batches. No checkout hooks, smudge filters,
// export substitutions, symlinks or submodule worktrees are involved.
func exportGitSources(ctx context.Context, root, revision, directory string) error {
	tree, err := command(ctx, root, []string{"ls-tree", "-rlz", revision})
	if err != nil {
		return err
	}
	dest, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer dest.Close()
	var names []string
	var ids []byte
	var out limitedOutput
	var size int
	flush := func() error {
		if len(ids) == 0 {
			return nil
		}
		out.data = out.data[:0]
		if err := runGit(ctx, root, []string{"cat-file", "--batch=%(objectsize)"}, ids, &out); err != nil {
			return err
		}
		data := out.data
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			header, content, ok := bytes.Cut(data, []byte{'\n'})
			n, err := strconv.Atoi(string(header))
			if !ok || err != nil || n < 0 || n >= len(content) || content[n] != '\n' {
				return errors.New("invalid Git blob batch")
			}
			data = content[n+1:]
			if bytes.IndexByte(content[:n], 0) >= 0 {
				continue
			}
			if err := dest.MkdirAll(filepath.Dir(name), 0700); err != nil {
				return err
			}
			if err := dest.WriteFile(name, content[:n], 0600); err != nil {
				return err
			}
		}
		names, ids, size = names[:0], ids[:0], 0
		return nil
	}
	for record := range bytes.SplitSeq(tree, []byte{0}) {
		if !bytes.HasPrefix(record, []byte("100")) {
			continue
		}
		meta, name, ok := strings.Cut(string(record), "\t")
		_, blob, regular := strings.Cut(meta, " blob ")
		id, count, _ := strings.Cut(blob, " ")
		n, err := strconv.Atoi(strings.TrimSpace(count))
		if !ok || !regular || err != nil || n < 0 || !filepath.IsLocal(name) {
			return errors.New("invalid Git tree record")
		}
		if n > protocol.FileComparisonLimit {
			continue
		}
		ids = append(append(ids, id...), '\n')
		names = append(names, filepath.FromSlash(name))
		size += n
		if size >= 4<<20 || len(names) == 1024 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}
