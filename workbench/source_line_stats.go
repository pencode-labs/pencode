package workbench

import (
	"bytes"
	"context"
	"strconv"
	"strings"
)

type sourceLineStats struct {
	root, added, deleted string
	sourceRepositoryFiles
}

// Compare the worktree directly to HEAD so a line edited both before and
// after staging is counted only once. Git quotes newlines in numstat paths.
func (r sourceRepository) lineCounts(status sourceRepositoryFiles) (added, deleted int, err error) {
	// Untracked files and files on an unborn branch are entirely new. Count
	// lines on the Git host without downloading or staging those files.
	args := []string{"grep", "--untracked", "--no-textconv", "-I", "-h", "-c", "-G", "-e", "^", "--"}
	base := len(args)
	tracked, size := false, 0
	for _, file := range status.files {
		if status.hasHead && file.Index != '?' {
			tracked = true
			continue
		}
		if strings.HasSuffix(file.Path, "/") {
			continue // A nested repository owns its own files.
		}
		// Bound both argument count and command length for remote and Windows Git.
		if len(args) > base && (len(args) == base+1024 || size+len(file.Path)+3 > 24000) {
			n, err := r.grepLineCount(args)
			if err != nil {
				return 0, 0, err
			}
			added += n
			args, size = args[:base], 0
		}
		args = append(args, file.Path)
		size += len(file.Path) + 3
	}
	if len(args) > base {
		n, err := r.grepLineCount(args)
		if err != nil {
			return 0, 0, err
		}
		added += n
	}
	if !tracked {
		return added, deleted, nil
	}
	data, err := r.command("diff", "--numstat", "--no-ext-diff", "--no-textconv", "HEAD", "--")
	if err != nil {
		return 0, 0, err
	}
	for line := range bytes.Lines(data) {
		plus, rest, _ := bytes.Cut(line, []byte{'\t'})
		if len(plus) == 1 && plus[0] == '-' {
			continue // Binary changes have no line counts.
		}
		minus, _, _ := bytes.Cut(rest, []byte{'\t'})
		a, err := strconv.Atoi(string(plus))
		if err != nil {
			return 0, 0, err
		}
		d, err := strconv.Atoi(string(minus))
		if err != nil {
			return 0, 0, err
		}
		added, deleted = added+a, deleted+d
	}
	return added, deleted, nil
}

func (r sourceRepository) grepLineCount(args []string) (int, error) {
	data, err := r.command(args...)
	if err != nil {
		if strings.HasSuffix(err.Error(), "exit status 1") {
			return 0, nil // No matches, e.g. only empty or binary files.
		}
		return 0, err
	}
	total := 0
	for line := range bytes.Lines(data) {
		n, err := strconv.Atoi(string(bytes.TrimSpace(line)))
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

func (s *pencodeSourceControl) cancelLineStats() {
	if s.statsCancel != nil {
		s.statsCancel()
		s.statsCancel, s.statsDone = nil, nil
	}
}

// Statistics never hold up repository actions. A new status read supersedes
// the previous counts even when the list of modified paths hasn't changed.
func (m *workspaceModel) updateSourceLineStats(s *pencodeSourceControl) bool {
	if s.statsDirty {
		s.cancelLineStats()
		s.statsDirty = false
		var batch []sourceLineStats
		for _, section := range s.changeSections {
			if len(section.files) > 0 {
				if batch == nil {
					batch = make([]sourceLineStats, 0, len(s.changeSections))
				}
				batch = append(batch, sourceLineStats{root: section.root, sourceRepositoryFiles: section.sourceRepositoryFiles})
			}
		}
		if len(batch) == 0 || m.backend == nil {
			return false
		}
		ctx, cancel := context.WithCancel(context.Background())
		done, backend, wake := make(chan []sourceLineStats, 1), m.backend, m.backgroundWake()
		s.statsCancel, s.statsDone = cancel, done
		go func() {
			for i := range batch {
				if ctx.Err() != nil {
					return
				}
				item := &batch[i]
				r := sourceRepository{Root: item.root, Backend: backend, Context: ctx}
				if a, d, err := r.lineCounts(item.sourceRepositoryFiles); err == nil {
					item.added, item.deleted = "+"+strconv.Itoa(a), "-"+strconv.Itoa(d)
				}
			}
			done <- batch
			if ctx.Err() == nil && wake != nil {
				wake()
			}
		}()
	}
	select {
	case results := <-s.statsDone:
		s.cancelLineStats()
		changed := false
		for _, item := range results {
			if section := s.selectedRepositories[item.root]; section != nil && (section.added != item.added || section.deleted != item.deleted) {
				section.added, section.deleted = item.added, item.deleted
				changed = true
			}
		}
		if changed {
			s.changeRevision++
		}
		return changed
	default:
		return false
	}
}
