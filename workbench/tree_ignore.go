package workbench

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/pencode-labs/pencode/client"
)

type treeIgnoreRoot struct {
	directory string // Git working directory.
	prefix    string // Its path relative to the workspace.
	foldCase  bool
}

// Cut a slash-separated directory on a component boundary. The returned
// suffix borrows the input, including for remote Windows workspaces.
func cutTreeDirectory(name, directory string, foldCase bool) (string, bool) {
	n := len(directory)
	if len(name) < n || len(name) > n && name[n] != '/' {
		return "", false
	}
	if name[:n] != directory && !(foldCase && strings.EqualFold(name[:n], directory)) {
		return "", false
	}
	return strings.TrimPrefix(name[n:], "/"), true
}

func newTreeIgnoreRoots(workspace string, repositories []string) []treeIgnoreRoot {
	windows := len(workspace) > 1 && workspace[1] == ':' || strings.HasPrefix(workspace, `\\`) || strings.HasPrefix(workspace, "//")
	root := workspace
	if windows {
		root = strings.ReplaceAll(root, `\`, "/")
	}
	root = strings.TrimRight(root, "/")
	roots := make([]treeIgnoreRoot, 0, len(repositories))
	for _, repo := range repositories {
		name := repo
		if windows {
			name = strings.ReplaceAll(name, `\`, "/")
		}
		name = strings.TrimRight(name, "/")
		prefix, inside := cutTreeDirectory(name, root, windows)
		if !inside {
			if _, ancestor := cutTreeDirectory(root, name, windows); !ancestor {
				continue
			}
			// Git resolves inherited ignore rules from the workspace directory.
			repo = workspace
		}
		roots = append(roots, treeIgnoreRoot{directory: repo, prefix: prefix, foldCase: windows})
	}
	slices.SortFunc(roots, func(a, b treeIgnoreRoot) int { return cmp.Compare(len(b.prefix), len(a.prefix)) })
	return roots
}

// Each path goes to its closest repository, once per page. Nested repositories
// claim their entries before the containing repository checks the remainder.
func markTreeGitIgnored(ctx context.Context, backend *client.Client, roots []treeIgnoreRoot, entries []treeEntry) bool {
	complete := true
	var paths [pencodeTreeBatchSize]string
	var indices [pencodeTreeBatchSize]int
	var claimed, ignored [pencodeTreeBatchSize]bool
	remaining := len(entries)
	for _, root := range roots {
		if remaining == 0 {
			break
		}
		count := 0
		for i, entry := range entries {
			if claimed[i] {
				continue
			}
			name := entry.Path
			if root.prefix != "" {
				var inside bool
				if name, inside = cutTreeDirectory(name, root.prefix, root.foldCase); !inside {
					continue
				}
				if name == "" {
					name = "."
				}
			}
			if strings.HasPrefix(name, ":") {
				name = "./" + name
			}
			paths[count], indices[count] = name, i
			claimed[i] = true
			count++
		}
		if count == 0 {
			continue
		}
		remaining -= count
		matches, err := backend.CheckGitIgnore(ctx, root.directory, paths[:count], ignored[:0])
		if err != nil {
			complete = false
			continue
		}
		for i, match := range matches {
			entries[indices[i]].Ignored = match
		}
	}
	return complete
}
