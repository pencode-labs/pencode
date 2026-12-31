package workbench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"iter"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/onix-engine/onix/scene"
	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/protocol"
)

const (
	sourceHistoryPageSize = 32
	sourceGraphRowHeight  = 32
)

type sourceRepository struct {
	Context context.Context
	Backend *client.Client
	Root    string
}
type sourceFile struct {
	Path, Previous string
	Index, Work    byte
	Conflict       bool
}
type sourceCommit struct {
	Hash, Parents, Subject, Author, Date, Refs string
	Edges                                      []sourceEdge
	Joins                                      []sourceEdge
	Lane, Color                                int
	Incoming                                   bool
}
type sourceEdge struct{ From, To, Color, ToColor int }
type sourceSnapshot struct {
	Repository   sourceRepository
	Branch       string
	HistoryRefs  string
	MergeMessage string
	Groups       [3][]sourceFile // conflicts, index, working tree
	Branches     []sourceBranch
	Files        []sourceFile
	sourceHistoryPage
	Sync     sourceSyncStatus
	HasHead  bool
	Rebasing bool
}
type sourceDiffKind uint8

const (
	sourceUnchanged sourceDiffKind = iota
	sourceDeleted
	sourceAdded
)

func (kind sourceDiffKind) class() string {
	switch kind {
	case sourceDeleted:
		return "deleted"
	case sourceAdded:
		return "added"
	default:
		return ""
	}
}

type sourceDiffRow struct {
	Left, Right             string
	Changes                 []sourceInlineChange
	LeftNumber, RightNumber int
	LeftKind, RightKind     sourceDiffKind
}
type sourceDiffView struct {
	Rows                     []sourceDiffRow
	Blocks                   []sourceDiffBlock
	changes                  []sourceInlineChange
	Layouts                  [2]scene.TextLineLayout2D
	CodeColumns, FirstChange int
}
type sourceDiffBlock struct {
	FirstRow, EndRow                         int
	LeftStart, LeftEnd, RightStart, RightEnd int
}
type sourceTab struct {
	graph                     *codeGraph
	branches                  *sourceBranchComparison
	merge                     *sourceMergeSelection
	comparison                *sourceComparison
	languageFiles             [2]*openFile
	Root, PreviousPath        string
	Key, Path, Revision, Kind string
	// Disk is the file read when opening; saving refuses to overwrite external edits.
	Disk                           string
	Local, Incoming, Result, Saved string
	DiffContent                    string
	SubmoduleSummary               string
	Blocks                         []sourceDiffBlock
	diffChanges                    []sourceInlineChange
	Rows                           []sourceDiffRow
	Highlight                      [3]sourceHighlight
	LineLayouts                    [2]scene.TextLineLayout2D
	pencodeEditHistory
	FirstRow         int
	CodeColumns      int
	DiffRevision     uint64
	tabOrder         uint64
	scrollApplied    [2][2]float32
	ScrollX, ScrollY float32
	Preview          bool
	Binary           bool
}

func (t *sourceTab) overviewTab() bool { return t.branches != nil || t.graph != nil }

func (t *sourceTab) textDiff() bool {
	return t != nil && !t.overviewTab() && !t.Binary && t.SubmoduleSummary == "" && t.Kind != "merge"
}

func (t *sourceTab) editable() bool {
	return t.Kind == "changes" && !t.Binary && t.SubmoduleSummary == ""
}

func (r sourceRepository) baseContext() context.Context {
	if r.Context != nil {
		return r.Context
	}
	return context.Background()
}

func (r sourceRepository) command(args ...string) ([]byte, error) {
	return r.Backend.Git(r.baseContext(), r.Root, args...)
}

func discoverSourceRepository(backend *client.Client, directory string) (sourceRepository, error) {
	r := sourceRepository{Root: directory, Backend: backend}
	data, err := r.command("rev-parse", "--show-toplevel")
	if err != nil {
		return r, err
	}
	r.Root = strings.TrimSuffix(string(data), "\n")
	return r, nil
}

func parseSourceStatus(data []byte) ([]sourceFile, error) {
	var files []sourceFile
	for len(data) > 0 {
		record, rest, ok := bytes.Cut(data, []byte{0})
		if !ok || len(record) < 4 || record[2] != ' ' {
			return nil, errors.New("invalid Git status record")
		}
		data = rest
		f := sourceFile{Path: string(record[3:]), Index: record[0], Work: record[1]}
		f.Conflict = f.Index == 'U' || f.Work == 'U' || f.Index == 'A' && f.Work == 'A' || f.Index == 'D' && f.Work == 'D'
		if f.Index == 'R' || f.Index == 'C' || f.Work == 'R' || f.Work == 'C' {
			previous, next, valid := bytes.Cut(data, []byte{0})
			if !valid {
				return nil, errors.New("invalid Git rename record")
			}
			f.Previous, data = string(previous), next
		}
		files = append(files, f)
	}
	slices.SortFunc(files, func(a, b sourceFile) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

// The C-locale porcelain v1 branch header precedes the NUL-separated paths.
// Neither spaces nor ".." are valid inside a Git ref name.
func parseStatusBranch(header string) (string, sourceSyncStatus, error) {
	var sync sourceSyncStatus
	name, ok := strings.CutPrefix(header, "## ")
	if !ok {
		return "", sync, errors.New("invalid Git branch header")
	}
	if name == "HEAD (no branch)" {
		return "", sync, nil
	}
	name = strings.TrimPrefix(name, "No commits yet on ")
	branch, upstream, _ := strings.Cut(name, "...")
	_, counts, tracked := strings.Cut(upstream, " [")
	if tracked && counts != "gone]" {
		for part := range strings.SplitSeq(strings.TrimSuffix(counts, "]"), ", ") {
			key, value, _ := strings.Cut(part, " ")
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return "", sync, errors.New("invalid Git branch counts")
			}
			switch key {
			case "ahead":
				sync.Ahead = n
			case "behind":
				sync.Behind = n
			default:
				return "", sync, errors.New("invalid Git branch counts")
			}
		}
	}
	return branch, sync, nil
}

func (r sourceRepository) fileStatus() (sourceSnapshot, error) {
	s := sourceSnapshot{Repository: r}
	data, err := r.snapshotStatus()
	if err != nil {
		return s, err
	}
	header, files, ok := bytes.Cut(data, []byte{0})
	if !ok {
		return s, errors.New("missing Git branch header")
	}
	if s.Branch, s.Sync, err = parseStatusBranch(string(header)); err != nil {
		return s, err
	}
	s.HasHead = !bytes.HasPrefix(header, []byte("## No commits yet on "))
	s.Files, err = parseSourceStatus(files)
	return s, err
}

func sourceFileGroups(files []sourceFile) (groups [3][]sourceFile) {
	for _, f := range files {
		if f.Conflict {
			groups[0] = append(groups[0], f)
			continue
		}
		if f.Index != ' ' && f.Index != '?' {
			groups[1] = append(groups[1], f)
		}
		if f.Work != ' ' || f.Index == '?' {
			groups[2] = append(groups[2], f)
		}
	}
	return groups
}

func (r sourceRepository) statusSnapshot() (sourceSnapshot, error) {
	s, err := r.fileStatus()
	if err != nil {
		return s, err
	}
	s.Groups = sourceFileGroups(s.Files)
	if head, err := r.command("rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err == nil {
		name := strings.TrimSpace(string(head))
		if ref, err := r.command("name-rev", "--name-only", "--no-undefined", name); err == nil {
			name = strings.TrimPrefix(strings.TrimSpace(string(ref)), "remotes/")
		}
		s.MergeMessage = "Merge from " + name
	}
	s.Rebasing, err = r.Backend.GitRebasing(r.baseContext(), r.Root)
	return s, err
}

func (r sourceRepository) snapshot(limit int) (sourceSnapshot, error) {
	s, err := r.statusSnapshot()
	if err != nil {
		return s, err
	}
	if s.Branches, err = r.branches(); err != nil {
		return s, err
	}
	head, headErr := r.command("rev-parse", "--verify", "HEAD")
	s.HasHead = headErr == nil
	if s.Branch == "" && s.HasHead {
		s.Branch = strings.TrimSpace(string(head))[:8] + " (detached)"
	}
	if !s.HasHead {
		return s, nil
	}
	refs, err := r.command("show-ref", "--head")
	if err != nil {
		return s, err
	}
	s.HistoryRefs = string(refs)
	s.sourceHistoryPage, err = r.historyPage(s.HistoryRefs, 0, limit, sourceGraph{})
	return s, err
}

func (r sourceRepository) refreshSnapshot(statusOnly bool) (sourceSnapshot, error) {
	if !statusOnly {
		return r.snapshot(sourceHistoryPageSize)
	}
	snapshot, err := r.statusSnapshot()
	if snapshot.Branch == "" {
		snapshot.Branch = r.headLabel()
	}
	return snapshot, err
}

type sourceSyncStatus struct{ Ahead, Behind int }

func (s sourceSnapshot) syncPending() bool {
	return !s.Rebasing && s.MergeMessage == "" && len(s.Files) == 0 && (s.Sync.Ahead != 0 || s.Sync.Behind != 0)
}

func (r sourceRepository) syncStatus() (sourceSyncStatus, error) {
	var status sourceSyncStatus
	data, err := r.command("rev-list", "--left-right", "--count", "HEAD...@{upstream}")
	if err != nil {
		return status, err
	}
	left, right, ok := strings.Cut(strings.TrimSpace(string(data)), "\t")
	if !ok {
		return status, errors.New("invalid Git synchronization counts")
	}
	if status.Ahead, err = strconv.Atoi(left); err != nil {
		return status, err
	}
	status.Behind, err = strconv.Atoi(right)
	return status, err
}

func (r sourceRepository) syncChanges() (bool, error) {
	data, err := r.command("status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return false, err
	}
	if len(data) != 0 {
		return false, errors.New("请先提交或清理工作区修改，再同步远程。")
	}
	if _, err := r.command("fetch"); err != nil {
		return false, err
	}
	status, err := r.syncStatus()
	if err != nil {
		return false, err
	}
	if status.Behind != 0 {
		if _, err := r.command("pull", "--no-rebase", "--no-edit"); err != nil {
			return true, err
		}
	}
	if status.Ahead != 0 {
		err = r.push()
	}
	return status.Behind != 0, err
}

type sourceHistoryPage struct {
	Commits []sourceCommit
	Graph   sourceGraph
	HasMore bool
}

// Pin the traversal to the captured ref tips. A branch change while loading a
// later page cannot shift offsets or duplicate commits in the current graph.
func (r sourceRepository) historyPage(refs string, offset, limit int, previous sourceGraph) (sourceHistoryPage, error) {
	page := sourceHistoryPage{Graph: sourceGraph{
		lanes:       slices.Clone(previous.lanes),
		nextColor:   previous.nextColor,
		headPending: previous.headPending,
	}}
	args := []string{"log", "--date-order", "--date=format:%Y-%m-%d %H:%M:%S", "--format=%H%x00%P%x00%s%x00%an%x00%ad%x00%D%x00", "--skip=" + strconv.Itoa(offset), "-n", strconv.Itoa(limit + 1)}
	for line := range strings.SplitSeq(refs, "\n") {
		if hash, ref, ok := strings.Cut(line, " "); ok {
			args = append(args, hash)
			if offset == 0 && ref == "HEAD" {
				page.Graph.lanes = append(page.Graph.lanes, sourceGraphLane{Hash: hash})
				page.Graph.headPending = true
			}
		}
	}
	args = append(args, "--")
	data, err := r.command(args...)
	if err != nil {
		return page, err
	}
	for len(data) > 0 {
		data = bytes.TrimLeft(data, "\n")
		if len(data) == 0 {
			break
		}
		if len(page.Commits) == limit {
			page.HasMore = true
			break
		}
		var fields [6]string
		for i := range fields {
			value, rest, ok := bytes.Cut(data, []byte{0})
			if !ok {
				return page, errors.New("invalid Git log record")
			}
			fields[i], data = string(value), rest
		}
		commit := sourceCommit{Hash: fields[0], Parents: fields[1], Subject: fields[2], Author: fields[3], Date: fields[4], Refs: fields[5]}
		page.Graph.append(&commit)
		page.Commits = append(page.Commits, commit)
	}
	return page, nil
}

type sourceGraphLane struct {
	Hash  string
	Color int
}

type sourceGraph struct {
	lanes, next []sourceGraphLane
	nextColor   uint8
	headPending bool // Lane zero is reserved and hidden until HEAD is visited.
}

func (g *sourceGraph) allocateColor(used uint8) int {
	color := g.nextColor
	for range sourceGraphColorCount {
		if used&(1<<color) == 0 {
			break
		}
		color = (color + 1) % sourceGraphColorCount
	}
	g.nextColor = (color + 1) % sourceGraphColorCount
	return int(color)
}

func (g *sourceGraph) append(c *sourceCommit) {
	lanes := g.lanes
	next := g.next[:0]
	lane := -1
	var usedColors uint8
	// Keep each branch pending until its parent commit is actually visited.
	// Several lanes may target that same parent; they join at its dot.
	for i, branch := range lanes {
		usedColors |= 1 << branch.Color
		if branch.Hash == c.Hash {
			if lane < 0 {
				lane = i
			} else {
				c.Joins = append(c.Joins, sourceEdge{From: i, To: lane, Color: branch.Color, ToColor: lanes[lane].Color})
			}
		} else {
			next = append(next, branch)
		}
	}
	c.Incoming = lane >= 0 && (lane != 0 || !g.headPending)
	if lane < 0 {
		lane = len(lanes)
		lanes = append(lanes, sourceGraphLane{Hash: c.Hash, Color: g.allocateColor(usedColors)})
		usedColors |= 1 << lanes[lane].Color
	}
	c.Lane, c.Color = lane, lanes[lane].Color
	survivors := len(next)
	parents := strings.Fields(c.Parents)
	for p, parent := range parents {
		position := len(next)
		color := c.Color
		if p == 0 {
			position = lane
		} else {
			color = g.allocateColor(usedColors)
			usedColors |= 1 << color
		}
		next = slices.Insert(next, position, sourceGraphLane{Hash: parent, Color: color})
	}
	survivor := 0
	for from, branch := range lanes {
		if from == lane {
			for p := range parents {
				to := lane
				if p != 0 {
					to = survivors + p
				}
				color := next[to].Color
				c.Edges = append(c.Edges, sourceEdge{From: from, To: to, Color: color, ToColor: next[to].Color})
			}
		} else if branch.Hash != c.Hash {
			to := survivor
			survivor++
			if from == 0 && g.headPending {
				continue
			}
			if len(parents) != 0 && to >= lane {
				to++
			}
			c.Edges = append(c.Edges, sourceEdge{From: from, To: to, Color: branch.Color, ToColor: next[to].Color})
		}
	}
	g.headPending = g.headPending && lane != 0
	g.lanes, g.next = next, lanes[:0]
}

func (r sourceRepository) commitFiles(hash string) ([]sourceFile, error) {
	data, err := r.command("diff-tree", "--root", "--no-commit-id", "--name-status", "-r", "-z", "-M", hash+"^!", "--")
	// Explicitly compare merges to their first parent, matching the history diff.
	if parents, e := r.command("rev-list", "--parents", "-n", "1", hash); e == nil && len(strings.Fields(string(parents))) > 1 {
		data, err = r.command("diff", "--name-status", "-z", "-M", hash+"^", hash, "--")
	}
	if err != nil {
		return nil, err
	}
	var files []sourceFile
	for len(data) > 0 {
		status, rest, ok := bytes.Cut(data, []byte{0})
		if !ok || len(status) == 0 {
			return nil, errors.New("invalid Git commit file record")
		}
		name, rest, ok := bytes.Cut(rest, []byte{0})
		if !ok {
			return nil, errors.New("invalid Git commit path")
		}
		f := sourceFile{Path: string(name), Index: status[0]}
		if f.Index == 'R' || f.Index == 'C' {
			name, rest, ok = bytes.Cut(rest, []byte{0})
			if !ok {
				return nil, errors.New("invalid Git commit rename")
			}
			f.Previous, f.Path = f.Path, string(name)
		}
		files, data = append(files, f), rest
	}
	slices.SortFunc(files, func(a, b sourceFile) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

func (r sourceRepository) validatePath(path string) (string, error) {
	if path == "" || strings.ContainsRune(path, 0) || filepath.IsAbs(path) {
		return "", errors.New("invalid repository path")
	}
	clean := filepath.Clean(filepath.FromSlash(path))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", errors.New("path is outside the repository")
	}
	return filepath.Join(r.Root, clean), nil
}

func (r sourceRepository) workFile(path string) ([]byte, error) {
	if _, err := r.validatePath(path); err != nil {
		return nil, err
	}
	data, err := r.Backend.WorkFile(r.baseContext(), r.Root, path)
	if len(data) > protocol.FileComparisonLimit {
		return nil, errors.New("file exceeds the 2 MiB text comparison limit")
	}
	return data, err
}

func (r sourceRepository) objectFile(revision, path string) ([]byte, error) {
	if _, err := r.validatePath(path); err != nil {
		return nil, err
	}
	object := revision + ":" + path
	size, err := r.command("cat-file", "-s", object)
	if err != nil {
		// An absent side is expected for added/deleted files and add/delete conflicts.
		return nil, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(size)))
	if err != nil || n > protocol.FileComparisonLimit {
		return nil, errors.New("file exceeds the 2 MiB text comparison limit")
	}
	return r.command("cat-file", "blob", object)
}

func sourceHasMarkers(value string) bool {
	for line := range strings.SplitSeq(value, "\n") {
		if sourceMarkerLine(line) {
			return true
		}
	}
	return false
}

func sourceMarkerLine(line string) bool {
	for _, marker := range [...]string{"<<<<<<<", "|||||||", "=======", ">>>>>>>"} {
		if strings.HasPrefix(line, marker) && (len(line) == len(marker) || line[len(marker)] == ' ' || line[len(marker)] == '\r') {
			return true
		}
	}
	return false
}

const sourceUnresolvedMessage = "请先解决以下文件的合并冲突，再暂存。"

type sourceUnresolvedFiles []string

func (files sourceUnresolvedFiles) Error() string {
	var message strings.Builder
	message.WriteString(sourceUnresolvedMessage + "\n")
	for _, name := range files {
		message.WriteByte('\n')
		if strings.ContainsAny(name, "\r\n") {
			name = strconv.Quote(name)
		}
		message.WriteString(name)
	}
	return message.String()
}

func (r sourceRepository) stage(files []sourceFile) error {
	// Validate the complete batch before touching the index.
	args := []string{"add", "--"}
	for _, f := range files {
		if _, err := r.validatePath(f.Path); err != nil {
			return err
		}
		args = append(args, f.Path)
		if f.Previous != "" && (f.Work == 'R' || f.Work == 'C') {
			if _, err := r.validatePath(f.Previous); err != nil {
				return err
			}
			args = append(args, f.Previous)
		}
	}
	if len(files) == 0 {
		return nil
	}
	unmerged, err := r.command(append([]string{"ls-files", "--unmerged", "-z", "--"}, args[2:]...)...)
	if err != nil {
		return err
	}
	conflicts := make(map[string]bool)
	for record := range bytes.SplitSeq(unmerged, []byte{0}) {
		if _, name, ok := bytes.Cut(record, []byte{'\t'}); ok {
			conflicts[string(name)] = true
		}
	}
	var unresolved sourceUnresolvedFiles
	for _, f := range files {
		if f.Conflict || conflicts[f.Path] {
			data, err := r.workFile(f.Path)
			if err != nil {
				return fmt.Errorf("%s: %w", f.Path, err)
			}
			if sourceHasMarkers(string(data)) {
				unresolved = append(unresolved, f.Path)
			}
		}
	}
	if len(unresolved) != 0 {
		return unresolved
	}
	_, err = r.command(args...)
	return err
}

func (r sourceRepository) unstage(files []sourceFile, hasHead bool) error {
	args := []string{"restore", "--staged", "--"}
	if !hasHead {
		args = []string{"rm", "--cached", "--ignore-unmatch", "--"}
	}
	for _, f := range files {
		if _, err := r.validatePath(f.Path); err != nil {
			return err
		}
		args = append(args, f.Path)
		if f.Previous != "" {
			args = append(args, f.Previous)
		}
	}
	if len(files) == 0 {
		return nil
	}
	_, err := r.command(args...)
	return err
}

func (r sourceRepository) discardChanges(files []sourceFile) error {
	for _, f := range files {
		_, err := r.validatePath(f.Path)
		if err != nil {
			return err
		}
		if f.Index == '?' || f.Work == '?' {
			workspace, err := r.Backend.OpenWorkspace(r.baseContext(), r.Root)
			if err == nil {
				err = r.Backend.Remove(r.baseContext(), workspace.ID, f.Path)
			}
			if err != nil {
				return err
			}
			continue
		}
		if _, err := r.command("restore", "--worktree", "--", f.Path); err != nil {
			return err
		}
	}
	return nil
}

func (r sourceRepository) commit(message string) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("请输入提交说明。")
	}
	status, err := r.command("status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return err
	}
	files, err := parseSourceStatus(status)
	if err != nil {
		return err
	}
	staged := false
	for _, file := range files {
		if file.Conflict {
			return errors.New("请先解决并暂存所有合并冲突，再提交。")
		}
		staged = staged || file.Index != ' ' && file.Index != '?'
	}
	if !staged {
		if err := r.stage(files); err != nil {
			return err
		}
	}
	_, err = r.command("commit", "-m", message)
	return err
}

func (r sourceRepository) openDiff(file sourceFile, kind, revision string) (*sourceTab, error) {
	return r.openFileDiff(file, kind, revision, false)
}

func (r sourceRepository) openFileDiff(file sourceFile, kind, revision string, custom bool) (*sourceTab, error) {
	t := &sourceTab{Key: kind + ":" + revision + ":" + file.Path, Path: file.Path, Kind: kind, Revision: revision}
	if summary, err := r.submoduleSummary(file, kind, revision); err != nil {
		return nil, err
	} else if summary != "" {
		t.SubmoduleSummary = summary
		return t, nil
	}
	var left, right []byte
	var err error
	oldPath := file.Path
	if file.Previous != "" {
		oldPath = file.Previous
		t.PreviousPath = oldPath
	}
	if custom && kind != "merge" {
		t.Binary = true
		t.comparison, err = r.comparisonInput(file, kind, revision, oldPath)
		return t, err
	}
	switch kind {
	case "merge":
		left, err = r.objectFile(":2", file.Path)
		if err == nil {
			right, err = r.objectFile(":3", file.Path)
		}
		if err == nil {
			var result []byte
			result, err = r.workFile(file.Path)
			t.Result, t.Saved, t.Disk = string(result), string(result), string(result)
		}
	case "history":
		if file.Index != 'A' {
			left, err = r.objectFile(revision+"^", oldPath)
		}
		if err == nil && file.Index != 'D' {
			right, err = r.objectFile(revision, file.Path)
		}
	case "staged":
		if file.Index != 'A' {
			left, err = r.objectFile("HEAD", oldPath)
		}
		if err == nil && file.Index != 'D' {
			right, err = r.objectFile("", file.Path)
		}
	default:
		if file.Index != '?' {
			left, err = r.objectFile("", file.Path)
		}
		if err == nil {
			right, err = r.workFile(file.Path)
		}
	}
	if err != nil {
		return nil, err
	}
	return r.compareFile(t, string(left), string(right))
}

func (r sourceRepository) compareFile(t *sourceTab, left, right string) (*sourceTab, error) {
	t.Binary = strings.IndexByte(left, 0) >= 0 || strings.IndexByte(right, 0) >= 0 || !utf8.ValidString(left) || !utf8.ValidString(right) || !utf8.ValidString(t.Result)
	if t.Binary {
		return t, nil
	}
	t.Local, t.Incoming = left, right
	if t.editable() {
		t.Result, t.Saved, t.Disk = right, right, right
	}
	diff, err := sourceDiffContext(r.baseContext(), r.Backend, left, right)
	t.initializeDiffView(diff)
	return t, err
}

// Git's bounded-memory diff algorithm supplies edit spans. Unchanged lines are
// included in the aligned result, with no quadratic Go LCS matrix.
func sourceDiff(backend *client.Client, left, right []byte) ([]sourceDiffRow, error) {
	view, err := sourceDiffContext(context.Background(), backend, string(left), string(right))
	return view.Rows, err
}

func sourceDiffContext(parent context.Context, backend *client.Client, left, right string) (sourceDiffView, error) {
	patch, err := backend.Diff(parent, left, right)
	if err != nil {
		return sourceDiffView{}, err
	}
	return alignSourceDiff(left, right, string(patch)), nil
}

type sourceLine struct {
	Text       string
	Start, End int
}

func sourceLines(value string) []sourceLine {
	lines := make([]sourceLine, 0, strings.Count(value, "\n")+1)
	offset := 0
	for text := range strings.SplitAfterSeq(value, "\n") {
		if text != "" {
			lines = append(lines, sourceLine{strings.TrimSuffix(text, "\n"), offset, offset + len(text)})
		}
		offset += len(text)
	}
	return lines
}

type sourceHunk struct{ start, count int }

// Git reports one-based ranges, except empty sides which point between lines.
func sourceHunks(patch string) iter.Seq2[sourceHunk, sourceHunk] {
	return func(yield func(sourceHunk, sourceHunk) bool) {
		for line := range strings.SplitSeq(patch, "\n") {
			if !strings.HasPrefix(line, "@@ -") {
				continue
			}
			leftRange, rest, found := strings.Cut(line[3:], " ")
			rightRange, _, endRange := strings.Cut(rest, " ")
			if !found || !endRange {
				continue
			}
			parseRange := func(value string) sourceHunk {
				a, b, has := strings.Cut(value[1:], ",")
				start, _ := strconv.Atoi(a)
				count := 1
				if has {
					count, _ = strconv.Atoi(b)
				}
				if count > 0 {
					start--
				}
				return sourceHunk{start, count}
			}
			if !yield(parseRange(leftRange), parseRange(rightRange)) {
				return
			}
		}
	}
}

func alignSourceDiff(left, right, patch string) sourceDiffView {
	var view sourceDiffView
	var inline sourceInlineDiffer
	alignSourceDiffInto(&view, &inline, left, right, patch)
	return view
}

// The caller exclusively owns the retained buffers until it publishes the view.
func alignSourceDiffInto(view *sourceDiffView, inline *sourceInlineDiffer, left, right, patch string) {
	// Stream line slices directly into rows; no document-sized sourceLine arrays.
	counts := [2]int{}
	for side, value := range [...]string{left, right} {
		counts[side] = strings.Count(value, "\n")
		if value != "" && !strings.HasSuffix(value, "\n") {
			counts[side]++
		}
	}
	clear(view.Rows)
	clear(view.changes)
	view.Rows = slices.Grow(view.Rows[:0], max(counts[0], counts[1]))
	view.Blocks = view.Blocks[:0]
	view.CodeColumns, view.FirstChange = 0, -1
	inline.changes = view.changes[:0]
	for side, count := range counts {
		view.Layouts[side].Offsets = slices.Grow(view.Layouts[side].Offsets[:0], count+1)
	}
	l, r, lb, rb := 0, 0, 0, 0
	nextLine := func(value string, offset *int) string {
		start := *offset
		end := len(value)
		if n := strings.IndexByte(value[start:], '\n'); n >= 0 {
			end = start + n
			*offset = end + 1
		} else {
			*offset = end
		}
		return value[start:end]
	}
	appendRows := func(lc, rc int, changed bool) {
		block := sourceDiffBlock{FirstRow: len(view.Rows), LeftStart: lb, RightStart: rb}
		for i := 0; i < max(lc, rc); i++ {
			row := sourceDiffRow{}
			if i < lc && l < counts[0] {
				row.Left, row.LeftNumber = nextLine(left, &lb), l+1
				view.Layouts[0].Offsets = append(view.Layouts[0].Offsets, float32(len(view.Rows)*20))
				l++
				if changed {
					row.LeftKind = sourceDeleted
				}
			}
			if i < rc && r < counts[1] {
				row.Right, row.RightNumber = nextLine(right, &rb), r+1
				view.Layouts[1].Offsets = append(view.Layouts[1].Offsets, float32(len(view.Rows)*20))
				r++
				if changed {
					row.RightKind = sourceAdded
				}
			}
			if changed && view.FirstChange < 0 {
				view.FirstChange = len(view.Rows)
			}
			if changed {
				row.Changes = inline.compare(row.Left, row.Right)
			}
			columns := sourceCodeColumns(row.Left)
			if row.Right != row.Left {
				columns = max(columns, sourceCodeColumns(row.Right))
			}
			view.CodeColumns = max(view.CodeColumns, columns)
			view.Rows = append(view.Rows, row)
		}
		if changed && len(view.Rows) > block.FirstRow {
			block.EndRow, block.LeftEnd, block.RightEnd = len(view.Rows), lb, rb
			view.Blocks = append(view.Blocks, block)
		}
	}
	for leftHunk, rightHunk := range sourceHunks(patch) {
		ls, lc, rs, rc := leftHunk.start, leftHunk.count, rightHunk.start, rightHunk.count
		appendRows(max(0, ls-l), max(0, rs-r), false)
		appendRows(lc, rc, true)
	}
	appendRows(counts[0]-l, counts[1]-r, false)
	for side, text := range [...]string{left, right} {
		layout := &view.Layouts[side]
		if text == "" || strings.HasSuffix(text, "\n") {
			layout.Offsets = append(layout.Offsets, float32(len(view.Rows)*20))
		}
		layout.Width, layout.Height = float32(view.CodeColumns*8+10), float32((len(view.Rows)+1)*20)
	}
	view.changes = inline.changes
}

func (r sourceRepository) saveMerge(t sourceTab) error {
	if sourceHasMarkers(t.Result) {
		return errors.New("请先移除所有冲突标记，再完成合并。")
	}
	if err := r.saveWorktree(t); err != nil {
		return err
	}
	_, err := r.command("add", "--", t.Path)
	return err
}

func (r sourceRepository) saveWorktree(t sourceTab) error {
	if _, err := r.validatePath(t.Path); err != nil {
		return err
	}
	return r.Backend.SaveFile(r.baseContext(), r.Root, t.Path, t.Disk, t.Result)
}

func (r sourceRepository) push() error {
	_, err := r.command("push")
	if sourcePushRejected(err) {
		if _, fetchErr := r.command("fetch"); fetchErr != nil {
			return fetchErr
		}
	}
	return err
}

func sourcePushRejected(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "(fetch first)") || strings.Contains(err.Error(), "(non-fast-forward)"))
}

func (result sourceResult) expectedGitError() bool {
	if result.Err == nil {
		return false
	}
	if sourcePushRejected(result.Err) {
		return true
	}
	switch result.Message {
	case "Changes synchronized", "Git pull completed", "Git merge completed", "Git rebase completed", "Git rebase-continue completed":
		return result.Snapshot != nil && len(result.Snapshot.Groups[0]) != 0
	}
	return false
}
