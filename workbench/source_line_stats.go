package workbench

import (
	"bytes"
	"context"
	"strconv"
	"strings"
)

type sourceLineCounts struct{ added, deleted string }

func formatSourceLineCounts(added, deleted int) sourceLineCounts {
	if added == 0 && deleted == 0 {
		return sourceLineCounts{"+0", "-0"}
	}
	return sourceLineCounts{"+" + strconv.Itoa(added), "-" + strconv.Itoa(deleted)}
}

func (counts sourceLineCounts) render(b *sourceVNodeView) {
	if counts.added != "" {
		b.text("span", "added", counts.added, "class", "sc-line-count sc-added")
		b.text("span", "deleted", counts.deleted, "class", "sc-line-count sc-deleted")
	}
}

type sourceLineStats struct {
	root string
	sourceLineCounts
	sourceRepositoryFiles
}

type sourceLineResult struct {
	total    sourceLineCounts
	sections []sourceLineStats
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

func (s *pencodeSourceControl) resetLineStats() {
	s.cancelLineStats()
	s.lineTotals = sourceLineCounts{}
	s.statsDirty = true
}

// Statistics never hold up repository actions. A new status read supersedes
// the previous counts even when the list of modified paths hasn't changed.
func (m *workspaceModel) updateSourceLineStats(s *pencodeSourceControl) bool {
	if s.statsDirty {
		s.cancelLineStats()
		s.statsDirty = false
		var batch []sourceLineStats
		if len(s.changeSections) == 0 && len(s.Snapshot.Files) > 0 {
			batch = []sourceLineStats{{root: s.Snapshot.Repository.Root, sourceRepositoryFiles: s.Snapshot.repositoryFiles()}}
		}
		for _, section := range s.changeSections {
			if len(section.files) > 0 {
				if batch == nil {
					batch = make([]sourceLineStats, 0, len(s.changeSections))
				}
				batch = append(batch, sourceLineStats{root: section.root, sourceRepositoryFiles: section.sourceRepositoryFiles})
			}
		}
		if len(batch) == 0 {
			return s.applyLineStats(sourceLineResult{total: formatSourceLineCounts(0, 0)})
		}
		if m.backend == nil {
			return false
		}
		ctx, cancel := context.WithCancel(context.Background())
		done, backend, wake := make(chan sourceLineResult, 1), m.backend, m.backgroundWake()
		s.statsCancel, s.statsDone = cancel, done
		go func() {
			var added, deleted int
			complete := true
			for i := range batch {
				if ctx.Err() != nil {
					return
				}
				item := &batch[i]
				r := sourceRepository{Root: item.root, Backend: backend, Context: ctx}
				a, d, err := r.lineCounts(item.sourceRepositoryFiles)
				if err != nil {
					complete = false
					continue
				}
				item.sourceLineCounts = formatSourceLineCounts(a, d)
				added, deleted = added+a, deleted+d
			}
			result := sourceLineResult{sections: batch}
			if len(batch) == 1 {
				result.total = batch[0].sourceLineCounts
			} else if complete {
				result.total = formatSourceLineCounts(added, deleted)
			}
			done <- result
			if ctx.Err() == nil && wake != nil {
				wake()
			}
		}()
	}
	select {
	case result := <-s.statsDone:
		s.cancelLineStats()
		return s.applyLineStats(result)
	default:
		return false
	}
}

func (s *pencodeSourceControl) applyLineStats(result sourceLineResult) bool {
	changed := s.lineTotals != result.total
	s.lineTotals = result.total
	for _, item := range result.sections {
		if section := s.selectedRepositories[item.root]; section != nil && section.sourceLineCounts != item.sourceLineCounts {
			section.sourceLineCounts = item.sourceLineCounts
			changed = true
		}
	}
	if changed {
		s.changeRevision++
	}
	return changed
}
