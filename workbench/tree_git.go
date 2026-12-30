package workbench

import (
	"path/filepath"
	"slices"
	"strings"
)

// Higher priorities win when several descendant states decorate a folder.
type treeGitStatus uint8

const (
	treeGitClean treeGitStatus = iota
	treeGitUntracked
	treeGitAdded
	treeGitRenamed
	treeGitDeleted
	treeGitModified
	treeGitConflict
)

type fileNameDecoration struct {
	git       treeGitStatus
	ignored   bool
	hasErrors bool
}

func (m *workspaceModel) fileNameDecoration(project *pencodeProject, entry treeEntry) fileNameDecoration {
	return fileNameDecoration{
		git:       project.treeGit.names[entry.Path],
		ignored:   entry.Ignored,
		hasErrors: !entry.IsDir && m.fileHasErrors(project, entry.Path),
	}
}

func (d fileNameDecoration) value() string {
	if d.ignored {
		return "ignored"
	}
	if d.hasErrors {
		return "error"
	}
	switch d.git {
	case treeGitUntracked:
		return "untracked"
	case treeGitAdded:
		return "added"
	case treeGitRenamed:
		return "renamed"
	case treeGitDeleted:
		return "deleted"
	case treeGitModified:
		return "modified"
	case treeGitConflict:
		return "conflict"
	default:
		return "clean"
	}
}

// Reuse the last position while scans and explorer moves preserve this path.
func (f *openFile) treeEntry(entries []treeEntry) treeEntry {
	if !f.untitled() {
		if i := f.treeIndex; i >= 0 && i < len(entries) && entries[i].Path == f.Path {
			return entries[i]
		}
		f.treeIndex = slices.IndexFunc(entries, func(entry treeEntry) bool { return entry.Path == f.Path })
		if f.treeIndex >= 0 {
			return entries[f.treeIndex]
		}
	}
	return treeEntry{Path: f.Path}
}

func treeGitFileStatus(file sourceFile) treeGitStatus {
	if file.Conflict {
		return treeGitConflict
	}
	status := file.Work
	if status == ' ' {
		status = file.Index
	}
	switch status {
	case '?':
		return treeGitUntracked
	case 'A':
		return treeGitAdded
	case 'R', 'C':
		return treeGitRenamed
	case 'D':
		return treeGitDeleted
	case 'M', 'T':
		return treeGitModified
	default:
		return treeGitClean
	}
}

type pencodeTreeGit struct {
	files map[string]sourceRepositoryFiles
	names map[string]treeGitStatus
}

// Refresh the other repositories too, without changing the source control
// selection. The selected repository's status is already in the job result.
// Rebuild only on Git results. Rendering uses one map lookup per visible row,
// independent of folding, the number of descendants, and directory scans.
func (git *pencodeTreeGit) update(project string, roots []string, files map[string]sourceRepositoryFiles, snapshot *sourceSnapshot) (countsChanged bool) {
	if git.files == nil {
		git.files = make(map[string]sourceRepositoryFiles)
		git.names = make(map[string]treeGitStatus)
	}
	for root := range git.files {
		if !slices.Contains(roots, root) {
			delete(git.files, root)
		}
	}
	for root, changes := range files {
		countsChanged = countsChanged || len(git.files[root].files) != len(changes.files)
		git.files[root] = changes
	}
	if snapshot != nil && snapshot.Repository.Root != "" {
		countsChanged = countsChanged || len(git.files[snapshot.Repository.Root].files) != len(snapshot.Files)
		git.files[snapshot.Repository.Root] = snapshot.repositoryFiles()
	}
	clear(git.names)
	for root, changes := range git.files {
		for _, file := range changes.files {
			name := strings.TrimRight(root, "/") + "/" + file.Path
			// Nested repositories own their contents; a parent may report the
			// repository directory itself as modified or untracked.
			if owner := sourceRepositoryForPath(roots, name); owner == root || name == owner {
				git.markPath(project, name, treeGitFileStatus(file))
			}
			if file.Previous != "" && (file.Index == 'R' || file.Work == 'R') {
				git.markPath(project, strings.TrimRight(root, "/")+"/"+file.Previous, treeGitDeleted)
			}
		}
	}
	return countsChanged
}

func (git *pencodeTreeGit) markPath(project, name string, status treeGitStatus) {
	relative, err := filepath.Rel(project, filepath.FromSlash(name))
	if err == nil && filepath.IsLocal(relative) && relative != "." {
		git.mark(filepath.ToSlash(relative), status)
	}
}

func (git *pencodeTreeGit) mark(name string, status treeGitStatus) {
	for {
		git.names[name] = max(git.names[name], status)
		end := strings.LastIndexByte(name, '/')
		if end < 0 {
			return
		}
		name = name[:end]
	}
}
