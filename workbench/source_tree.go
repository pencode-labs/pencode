package workbench

import (
	"iter"
	"path"
	"slices"
	"strings"
)

const (
	sourceChangeRowHeight   = 27
	sourceChangeGroupHeight = 32
	sourceChangeOverscan    = 8
)

type sourceTreeRow struct {
	File  *sourceFile // nil for directories
	Path  string
	Depth int
}

var sourceChangeGroups = [...]struct{ Kind, Label string }{
	{"merge", "Merge Changes"}, {"staged", "Staged Changes"}, {"changes", "Changes"},
}

type sourceRowRange struct{ First, End int }

type sourceTreeCache struct {
	files    *sourceFile
	rows     []sourceTreeRow
	count    int
	revision uint64
}

func (tree *sourceTreeCache) update(kind string, files []sourceFile, collapsed map[string]bool, revision uint64) []sourceTreeRow {
	first := sourceFirst(files)
	if tree.files != first || tree.count != len(files) || tree.revision != revision {
		tree.files, tree.count, tree.revision = first, len(files), revision
		previous := tree.rows
		tree.rows = previous[:0]
		if !collapsed["group:"+kind] {
			tree.rows = slices.AppendSeq(tree.rows, sourceTreeRows(kind, files, collapsed))
		}
		if len(previous) > len(tree.rows) {
			clear(previous[len(tree.rows):])
		}
	}
	return tree.rows
}

func (tree *sourceTreeCache) height() int {
	if tree.count == 0 {
		return 0
	}
	return sourceChangeGroupHeight + len(tree.rows)*sourceChangeRowHeight
}

func (s *pencodeSourceControl) changeRanges() (windows [3]sourceRowRange) {
	height := s.changesHeight
	if height <= 0 {
		height = 400
	}
	// All selected repositories share one viewport. Measure the visible rows
	// above Changes before and after staging, including folded group headings.
	total := 0
	measure := func(trees *[3]sourceTreeCache, groups *[3][]sourceFile, collapsed map[string]bool, revision uint64, restore bool) {
		anchor := restore && len(groups[2]) > 0 && len(groups[2]) < trees[2].count
		oldTop := 0
		if anchor {
			oldTop = total + trees[0].height() + trees[1].height()
			anchor = float32(oldTop) < s.changesPosition+height && float32(oldTop+trees[2].height()) > s.changesPosition
		}
		for i, group := range sourceChangeGroups {
			if anchor && i == 2 {
				s.changesPosition = max(0, s.changesPosition+float32(total-oldTop))
			}
			trees[i].update(group.Kind, groups[i], collapsed, revision)
			total += trees[i].height()
		}
	}
	if len(s.changeSections) == 0 {
		measure(&s.changeTrees, &s.Snapshot.Groups, s.Collapsed, s.TreeRevision, s.restoreChanges)
	} else {
		for _, section := range s.changeSections {
			total += sourceChangeGroupHeight
			if !section.folded {
				measure(&section.trees, &section.groups, section.collapsed, section.revision, s.restoreChanges && section.root == s.Snapshot.Repository.Root)
			}
		}
	}
	position := min(s.changesPosition, max(0, float32(total)-height))
	if s.restoreChanges {
		s.changesPosition = position
	}
	// Keep a whole scroll band mounted; sub-row wheel and momentum updates
	// reuse native transforms without reconciling the panel again.
	position = float32(int(position) / (sourceChangeRowHeight * sourceChangeOverscan) * (sourceChangeRowHeight * sourceChangeOverscan))
	top := 0
	ranges := func(trees *[3]sourceTreeCache) (ranges [3]sourceRowRange) {
		for i := range trees {
			if trees[i].count == 0 {
				continue
			}
			top += sourceChangeGroupHeight
			count := len(trees[i].rows)
			first := min(count, max(0, int(position-float32(top))/sourceChangeRowHeight-sourceChangeOverscan))
			end := min(count, max(first, int(position+height-float32(top))/sourceChangeRowHeight+2*sourceChangeOverscan+1))
			ranges[i] = sourceRowRange{First: first, End: end}
			top += count * sourceChangeRowHeight
		}
		return
	}
	if len(s.changeSections) == 0 {
		return ranges(&s.changeTrees)
	}
	for _, section := range s.changeSections {
		top += sourceChangeGroupHeight
		if !section.folded {
			if next := ranges(&section.trees); next != section.windows {
				section.windows = next
				s.changeRevision++
			}
		}
	}
	return
}

// Git paths are sorted, so shared directories can be emitted in one pass.
func sourceTreeRows(kind string, files []sourceFile, collapsed map[string]bool) iter.Seq[sourceTreeRow] {
	return func(yield func(sourceTreeRow) bool) {
		previous := ""
		for i := range files {
			file := &files[i]
			dir := path.Dir(file.Path)
			if dir == "." {
				dir = ""
			}
			hidden := false
			start, depth := 0, 0
			for start < len(dir) {
				end := strings.IndexByte(dir[start:], '/')
				if end < 0 {
					end = len(dir)
				} else {
					end += start
				}
				folder := dir[:end]
				shared := strings.HasPrefix(previous, folder) && (len(previous) == len(folder) || previous[len(folder)] == '/')
				if !shared {
					if !yield(sourceTreeRow{Path: folder, Depth: depth}) {
						return
					}
				}
				if collapsed[kind+":"+folder] {
					hidden = true
					break
				}
				start, depth = end+1, depth+1
			}
			previous = dir
			if !hidden && !yield(sourceTreeRow{Path: file.Path, File: file, Depth: depth}) {
				return
			}
		}
	}
}

// Sizing and rendering share the same cached traversal.
func (s *pencodeSourceControl) historyTree() []sourceTreeRow {
	return s.commitTree.update("history", s.CommitFiles, s.Collapsed, s.TreeRevision)
}
