package workbench

import (
	"errors"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const gitHistoryOpenPrefix = "sc-open:git-history:"

type gitHistoryCommit struct {
	id, subject, author, shortHash, date, tooltip string
}

type gitHistoryQuery struct {
	root, relative, head, commit string
	offset                       int
}

type gitHistoryResult struct {
	commits []gitHistoryCommit
	files   []sourceFile
	query   gitHistoryQuery
	more    bool
}

type gitFileHistory struct {
	commits  []gitHistoryCommit
	files    []sourceFile
	selected string
	query    gitHistoryQuery
	more     bool
}

func executeGitHistory(j *fileIOJob) (*gitHistoryResult, error) {
	q := *j.gitHistory
	r := sourceRepository{Root: q.root, Backend: j.backend, Context: j.ctx}
	if q.root == "" {
		r.Root = j.root
		directory := j.relative
		if !j.directory {
			directory = path.Dir(directory)
		}
		args := []string{"rev-parse", "--show-toplevel"}
		if directory != "" && directory != "." {
			args = append([]string{"-C", directory}, args...)
		}
		top, err := r.command(args...)
		if err != nil {
			return nil, err
		}
		q.root = strings.TrimSuffix(string(top), "\n")
		r.Root = q.root
		target := editorFilePath(j.root, j.relative)
		if sourceRepositoryForPath([]string{r.Root}, target) == "" {
			return nil, errors.New("path is outside the repository")
		}
		q.relative = strings.TrimPrefix(target[len(strings.TrimRight(r.Root, "/")):], "/")
		head, err := r.command("rev-parse", "--revs-only", "HEAD")
		if err != nil {
			return nil, err
		}
		q.head = strings.TrimSpace(string(head))
	}
	result := &gitHistoryResult{query: q}
	if q.head == "" {
		return result, nil // Unborn HEAD.
	}
	if q.commit != "" {
		files, err := r.commitFiles(q.commit)
		if err != nil {
			return nil, err
		}
		if q.relative != "" {
			files = slices.DeleteFunc(files, func(f sourceFile) bool {
				return !pencodeResourceContains(q.relative, f.Path) && !pencodeResourceContains(q.relative, f.Previous)
			})
		}
		result.files = files
		return result, nil
	}

	// Keep later pages anchored to the HEAD captured when the list was opened.
	args := []string{"log", "-z", "--no-notes", "--no-show-signature", "--date=format-local:%Y-%m-%d %H:%M",
		"--format=%H%x00%s%x00%an%x00%ad", "--skip=" + strconv.Itoa(q.offset), "-n", strconv.Itoa(sourceHistoryPageSize + 1), q.head, "--"}
	if q.relative != "" {
		args = append(args, q.relative)
	}
	data, err := r.command(args...)
	if err != nil {
		return nil, err
	}
	if len(data) != 0 {
		result.commits = make([]gitHistoryCommit, 0, sourceHistoryPageSize)
	}
	year := time.Now().Format("2006-")
	for records := string(data); records != ""; {
		if len(result.commits) == sourceHistoryPageSize {
			result.more = true
			break
		}
		var fields [4]string
		for i := range fields {
			var ok bool
			fields[i], records, ok = strings.Cut(records, "\x00")
			if !ok {
				return nil, errors.New("invalid Git log record")
			}
		}
		hash, subject, author, date := fields[0], fields[1], fields[2], fields[3]
		result.commits = append(result.commits, gitHistoryCommit{
			id: gitHistoryOpenPrefix + hash, subject: subject, author: author,
			date: strings.TrimPrefix(date, year), shortHash: hash[:min(8, len(hash))],
			tooltip: subject + "\n" + author + " · " + date + "\n" + hash,
		})
	}
	return result, nil
}

func (m *workspaceModel) loadGitHistory(q gitHistoryQuery) {
	p := m.activeProjectState()
	if p == nil {
		return
	}
	h := &p.sourceControl.history
	if h.loading != nil {
		h.loading.cancel()
		h.loading = nil
	}
	h.refresh, h.err = false, ""
	j := &fileIOJob{kind: fileGitHistory, root: p.Path, project: p, relative: h.scope, directory: h.directory || h.scope == "", gitHistory: &q}
	if err := m.submitFileIO(j); err != nil {
		h.err = err.Error()
	} else {
		h.loading = j
	}
	h.revision++
}

func (g *gitFileHistory) accept(q *gitHistoryQuery, result *gitHistoryResult) {
	switch {
	case q.commit != "":
		g.files = result.files
	case q.offset == 0:
		g.commits, g.query, g.more = result.commits, result.query, result.more
		g.selected, g.files = "", nil
	default:
		g.commits = append(g.commits, result.commits...)
		g.more = result.more
	}
}

func (h *localHistory) isGitCommitToggle(id string) bool {
	ref, ok := strings.CutPrefix(id, gitHistoryOpenPrefix)
	return ok && h.git != nil && (h.directory || h.scope == "") && !strings.Contains(ref, ":")
}

func (m *workspaceModel) openGitHistory(id string) {
	s := m.sourceState()
	h := &s.history
	g := h.git
	if !h.expanded || g == nil {
		return
	}
	hash, encoded, isFile := strings.Cut(strings.TrimPrefix(id, gitHistoryOpenPrefix), ":")
	if id == g.selected && (h.directory || h.scope == "") {
		g.selected, g.files = "", nil
		if j := h.loading; j != nil && j.gitHistory.commit == hash {
			j.cancel()
			h.loading = nil
		}
		h.revision++
		return
	}
	if isFile {
		if id[:len(gitHistoryOpenPrefix)+len(hash)] != g.selected {
			return
		}
		name, err := url.PathUnescape(encoded)
		if err != nil {
			return
		}
		for _, file := range g.files {
			if name == file.Path {
				m.openGitHistoryDiff(id, hash, file)
				return
			}
		}
		return
	}
	for _, commit := range g.commits {
		if commit.id != id {
			continue
		}
		g.selected, g.files = id, nil
		h.revision++
		if h.directory || h.scope == "" {
			q := g.query
			q.commit = hash
			m.loadGitHistory(q)
		} else {
			m.openGitHistoryDiff(id, hash, sourceFile{Path: g.query.relative})
		}
		return
	}
}

func (m *workspaceModel) openGitHistoryDiff(id, hash string, file sourceFile) {
	s := m.sourceState()
	root := s.history.git.query.root
	r := sourceRepository{Root: root, Backend: m.backend, Context: s.Context}
	name := file.Path
	custom := m.comparisonProvider(name) != nil
	key := "git-history:" + root + ":" + hash + ":" + name
	s.Selection++
	s.OpenID, s.OpenKey, s.OpenPinned = id, key, false
	m.sourceJob(sourceQuery, func() sourceResult {
		if file.Index == 0 {
			files, err := r.commitFiles(hash)
			if err != nil {
				return sourceResult{Err: err}
			}
			for _, change := range files {
				if change.Path == name || change.Previous == name {
					file = change
					break
				}
			}
		}
		tab, err := r.openFileDiff(file, "history", hash, custom)
		if tab != nil {
			tab.Key, tab.Root, tab.Preview = key, root, true
		}
		return sourceResult{Tab: tab, Err: err}
	})
}

func (m *workspaceModel) renderGitHistory(b *sourceVNodeView, h *localHistory) {
	g := h.git
	group := h.directory || h.scope == ""
	for i := range g.commits {
		commit := &g.commits[i]
		selected := g.selected == commit.id
		b.open("button", commit.id, "id", commit.id, "type", "button", "class", "sc-local-version sc-history-commit", "aria-pressed", boolAttribute(selected), "aria-haspopup", "menu", "title", commit.tooltip)
		icon, foreground := "icons/git-commit.svg", "icon.foreground"
		if selected {
			foreground = "list.activeSelectionForeground"
		}
		if group {
			b.attr("aria-expanded", boolAttribute(selected))
			icon = "icons/chevron-right.svg"
			if selected {
				icon = "icons/chevron-down.svg"
			}
		}
		b.text("img", "icon", "", "src", m.themedIcon(icon, foreground), "alt", "", "class", "sc-icon", "aria-hidden", "true")
		b.text("span", "subject", commit.subject, "class", "sc-subject")
		b.text("span", "author", commit.author, "class", "sc-meta sc-history-author")
		b.text("span", "hash", commit.shortHash, "class", "sc-meta sc-history-hash")
		b.text("span", "date", commit.date, "class", "sc-meta sc-history-date")
		b.close()
		if selected {
			for _, file := range g.files {
				id := commit.id + ":" + url.PathEscape(file.Path)
				b.open("button", id, "id", id, "type", "button", "class", "sc-local-version sc-history-file", "title", file.Path)
				m.sourceFileIcon(b, "icon", path.Base(file.Path), false, false)
				b.text("span", "path", file.Path, "class", "sc-subject")
				b.fileStatus(file.Index)
				b.close()
			}
		}
	}
	if g.more {
		sourceButton(b, "sc-local-more", m.tr("加载更早的版本"), h.loading != nil)
	}
}
