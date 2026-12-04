package workbench

import (
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/protocol"
)

const (
	pencodeTreeBatchSize    = protocol.IndexPageSize
	pencodeTreeFrameBatches = 4
	pencodeTreeLoading      = "正在加载项目目录…"
	pencodeTreeReloading    = "正在从磁盘重新加载…"
)

type treeScanMode uint8

const (
	treeScanInitial treeScanMode = iota // Publish the first tree progressively.
	treeScanDisk                        // Verify every directory against disk.
	treeScanChanges                     // Use the watcher's dirty directories.
)

// Only the foreground model owns project state. The worker transfers entries
// through two reusable buffers, bounding both memory and work per frame.
type pencodeTreeBatch struct {
	err     error
	edits   []protocol.IndexEdit
	entries [pencodeTreeBatchSize]treeEntry
	index   uint64
	count   int
	preview bool
	done    bool
}

type pencodeProjectScan struct {
	cancel       context.CancelFunc
	results      chan *pencodeTreeBatch
	buffers      chan *pencodeTreeBatch
	entries      []treeEntry
	repositories []string
	previous     uint64
	loaded       int // Initial indexed rows, or consumed rows of the previous tree during refresh.
	first, last  int
	mode         treeScanMode
	rowsChanged  bool
	preview      bool
}

func newBackendProjectScan(backend *client.Client, workspace protocol.Workspace, mode treeScanMode, previous uint64, previousRows int, repositories []string, wake func(), ready <-chan struct{}) *pencodeProjectScan {
	ctx, cancel := context.WithCancel(context.Background())
	scan := &pencodeProjectScan{cancel: cancel, mode: mode, previous: previous, results: make(chan *pencodeTreeBatch, 2), buffers: make(chan *pencodeTreeBatch, 2)}
	for range 2 {
		scan.buffers <- new(pencodeTreeBatch)
	}
	go func() {
		defer close(scan.results)
		if mode == treeScanInitial {
			// Root rows must not wait for recursive watch setup or indexing.
			entries, err := (client.Directories{Client: backend, Workspace: workspace.ID, Context: ctx}).ReadDir(".")
			if err == nil && scan.publishRoot(ctx, entries, wake) != nil {
				return
			}
		}
		if ready != nil {
			select {
			case <-ctx.Done():
				return
			case <-ready:
			}
		}
		var id uint64
		var err error
		if mode == treeScanChanges {
			id, err = backend.RefreshIndex(ctx, workspace.Path, previous)
		} else {
			id, err = backend.RescanIndex(ctx, workspace.Path, previous)
		}
		complete := false
		defer func() {
			if !complete && id != 0 {
				closeCtx, stop := context.WithTimeout(context.Background(), time.Second)
				defer stop()
				_ = backend.CloseIndex(closeCtx, id)
			}
		}()
		if repositories == nil {
			repositories, _ = backend.IndexRepositories(ctx, workspace.Path, id)
		}
		ignore := newTreeIgnoreRoots(workspace.Path, repositories)
		offset := 0
		var entries []protocol.IndexEntry
		var edits []protocol.IndexEdit
		if err == nil && previousRows >= 0 && previous != 0 {
			edits, entries, err = backend.IndexDelta(ctx, id, previous, previousRows)
		}
		for {
			var batch *pencodeTreeBatch
			select {
			case <-ctx.Done():
				return
			case batch = <-scan.buffers:
			}
			done, message := edits != nil, ""
			if !done && err == nil {
				entries, done, message, err = backend.IndexPage(ctx, id, offset, entries[:0])
			}
			batch.index, batch.edits = id, edits
			for _, entry := range entries {
				batch.entries[batch.count] = treeEntry{Path: entry.Path, Depth: entry.Depth, IsDir: entry.Directory, Openable: !entry.Directory && isTextFile(entry.Name())}
				batch.count++
			}
			if !markTreeGitIgnored(ctx, backend, ignore, batch.entries[:batch.count]) {
				// Retry decorations for the entire tree after an incomplete Git query.
				repositories = nil
			}
			offset += len(entries)
			if message != "" && err == nil {
				err = fmt.Errorf("%s", message)
			}
			batch.done, batch.err = done || err != nil, err
			finished := batch.done
			if finished {
				scan.repositories = repositories
			}
			success := finished && batch.err == nil
			select {
			case <-ctx.Done():
				return
			case scan.results <- batch:
				complete = success
				if wake != nil {
					wake()
				}
			}
			if finished {
				return
			}
		}
	}()
	return scan
}

func compareTreeNames(a string, aDir bool, b string, bDir bool) int {
	if aDir != bDir {
		if aDir {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

func (scan *pencodeProjectScan) publishRoot(ctx context.Context, entries []fs.DirEntry, wake func()) error {
	slices.SortFunc(entries, func(a, b fs.DirEntry) int {
		return compareTreeNames(a.Name(), a.IsDir(), b.Name(), b.IsDir())
	})
	offset := 0
	for offset < len(entries) {
		var batch *pencodeTreeBatch
		select {
		case <-ctx.Done():
			return ctx.Err()
		case batch = <-scan.buffers:
		}
		batch.preview = true
		for offset < len(entries) && batch.count < len(batch.entries) {
			entry := entries[offset]
			offset++
			name := entry.Name()
			if skipProjectEntry(name) {
				continue
			}
			batch.entries[batch.count] = treeEntry{Path: name, IsDir: entry.IsDir(), Openable: !entry.IsDir() && isTextFile(name)}
			batch.count++
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case scan.results <- batch:
			if wake != nil {
				wake()
			}
		}
	}
	return ctx.Err()
}

// Keep unread root siblings after the indexed prefix, so a slow subtree cannot
// hide them. Only this small tail moves when a new index page arrives.
func (scan *pencodeProjectScan) appendBatch(project *pencodeProject, batch *pencodeTreeBatch) {
	if batch.preview {
		scan.preview = true
	}
	if batch.preview || !scan.preview {
		project.Entries = append(project.Entries, batch.entries[:batch.count]...)
		return
	}
	entries := project.Entries
	remaining := scan.loaded
	for _, entry := range batch.entries[:batch.count] {
		if entry.Depth != 0 {
			continue
		}
		for remaining < len(entries) && compareTreeNames(entries[remaining].Name(), entries[remaining].IsDir, entry.Name(), entry.IsDir) <= 0 {
			remaining++
		}
	}
	if batch.done && batch.err == nil {
		remaining = len(entries)
	}
	end := scan.loaded + batch.count
	length := end + len(entries) - remaining
	if length > len(entries) {
		entries = slices.Grow(entries, length-len(entries))[:length]
	}
	copy(entries[end:], entries[remaining:len(project.Entries)])
	copy(entries[scan.loaded:end], batch.entries[:batch.count])
	clear(entries[length:])
	project.Entries = entries[:length]
	scan.loaded = end
}

func (project *pencodeProject) loadingTree() bool {
	return project.scan != nil && project.scan.mode == treeScanInitial
}

func (project *pencodeProject) stopScan() {
	if project.scan != nil {
		project.scan.cancel()
		project.scan = nil
	}
}

// Match the indexer's preorder: directories precede files among siblings, and
// each directory precedes its descendants. Paths have slash separators on every host.
func compareTreeEntries(a, b treeEntry) int {
	if a.Path == b.Path && a.IsDir == b.IsDir {
		return 0
	}
	left, right := a.Path, b.Path
	for {
		x, xs, xChild := strings.Cut(left, "/")
		y, ys, yChild := strings.Cut(right, "/")
		if order := compareTreeNames(x, xChild || a.IsDir, y, yChild || b.IsDir); order != 0 {
			return order
		}
		if !xChild || !yChild {
			return cmp.Compare(len(xs), len(ys))
		}
		left, right = xs, ys
	}
}

// Merge successive pages against the visible tree. Buffer only the replacement
// interval; insertions and deletions do not copy the unchanged tail.
func (scan *pencodeProjectScan) stage(previous, page []treeEntry) {
	for _, entry := range page {
		start := scan.loaded
		order := -1
		for scan.loaded < len(previous) {
			order = compareTreeEntries(previous[scan.loaded], entry)
			if order >= 0 {
				break
			}
			scan.loaded++
		}
		sameRow := false
		if order == 0 {
			old := previous[scan.loaded]
			if scan.loaded > start {
				scan.rowsChanged = true
				scan.replace(previous, start, scan.loaded)
				start = scan.loaded
			}
			sameRow = old.Depth == entry.Depth
			scan.loaded++
			if sameRow && old.Ignored == entry.Ignored && old.Openable == entry.Openable {
				continue
			}
			entry.Path = old.Path
		}
		scan.rowsChanged = scan.rowsChanged || !sameRow
		scan.replace(previous, start, scan.loaded)
		scan.entries = append(scan.entries, entry)
	}
}

// Join disjoint edits by borrowing the original rows between them.
func (scan *pencodeProjectScan) replace(previous []treeEntry, start, end int) {
	if scan.first == scan.last && len(scan.entries) == 0 {
		scan.first = start
	} else {
		scan.entries = append(scan.entries, previous[scan.last:start]...)
	}
	scan.last = end
}

func (scan *pencodeProjectScan) commit(project *pencodeProject) bool {
	rows := project.Entries
	if scan.loaded < len(rows) {
		scan.rowsChanged = true
		scan.replace(rows, scan.loaded, len(rows))
	}
	if !scan.rowsChanged {
		// Preserve directory boundaries populated by layout while scanning.
		for i, entry := range scan.entries {
			rows[scan.first+i].Ignored = entry.Ignored
			rows[scan.first+i].Openable = entry.Openable
		}
		return len(scan.entries) != 0
	}
	project.applyIndexEdits([]protocol.IndexEdit{{Start: scan.first, Removed: scan.last - scan.first, Inserted: len(scan.entries)}}, scan.entries)
	return true
}

// Apply disjoint replacements in place. First close all removed ranges, then
// expand backwards to insert the new rows without overwriting unread rows.
func (project *pencodeProject) applyIndexEdits(edits []protocol.IndexEdit, added []treeEntry) {
	rows := project.Entries
	tree := &project.tree
	indexedRemoval := len(added) == 0 && tree.source == sourceFirst(rows) && tree.indexed == len(rows)
	if indexedRemoval {
		tree.removeIndexedRows(rows, edits)
	}
	if len(edits) == 1 {
		edit := edits[0]
		rows = slices.Replace(rows, edit.Start, edit.Start+edit.Removed, added...)
	} else {
		read, write := edits[0].Start, edits[0].Start
		for _, edit := range edits {
			write += copy(rows[write:], rows[read:edit.Start])
			read = edit.Start + edit.Removed
		}
		kept := write + copy(rows[write:], rows[read:])
		removed := len(rows) - kept
		size := kept + len(added)
		if size < len(rows) {
			clear(rows[size:])
		}
		rows = slices.Grow(rows[:kept], len(added))[:size]
		for i := len(edits) - 1; i >= 0; i-- {
			edit := edits[i]
			removed -= edit.Removed
			start := edit.Start - removed
			// The retained suffix moves right by the remaining insertions.
			copy(rows[start+len(added):], rows[start:kept])
			kept = start
			cut := len(added) - edit.Inserted
			copy(rows[start+cut:], added[cut:])
			added = added[:cut]
		}
	}
	if cap(rows) > max(pencodeTreeBatchSize, 2*len(rows)) {
		rows = slices.Clone(rows)
	}
	project.Entries = rows
	tree.revision++
	if indexedRemoval && tree.source != nil {
		tree.source, tree.indexed, tree.entries = sourceFirst(rows), len(rows), len(rows)
	} else {
		tree.source = nil
	}
}

func (model *workspaceModel) startProjectScan(project *pencodeProject, mode treeScanMode) {
	if project.Loose {
		return
	}
	previous := project.index
	if mode == treeScanInitial && (previous != 0 || len(project.Entries) != 0) {
		mode = treeScanDisk
	}
	previousRows := -1
	var repositories []string
	if mode == treeScanChanges {
		repositories = project.treeRepositories
		if project.scan == nil && !project.tree.moved && repositories != nil {
			previousRows = len(project.Entries)
		}
	}
	project.stopScan()
	switch mode {
	case treeScanInitial:
		project.Status = pencodeTreeLoading
	case treeScanDisk:
		project.Status = pencodeTreeReloading
	}
	var wake func()
	if model.app != nil {
		wake = model.app.RequestRender
		if wakeAt := model.app.WakeAt; wakeAt != nil {
			// A deadline survives a concurrent frame consuming its render
			// request, so results can wake an otherwise idle application.
			wake = func() { wakeAt(time.Now()) }
		}
	}
	var ready <-chan struct{}
	if project.watch != nil {
		ready = project.watch.ready
	}
	project.scan = newBackendProjectScan(project.backend, project.workspace, mode, previous, previousRows, repositories, wake, ready)
}

func (model *workspaceModel) pollProjectScans() bool {
	changed, pending := false, false
	for _, project := range model.projects {
		scan := project.scan
		if scan == nil {
			continue
		}
	read:
		for range pencodeTreeFrameBatches {
			select {
			case batch, ok := <-scan.results:
				if !ok {
					break read
				}
				if scan.mode != treeScanInitial {
					if !batch.preview && batch.edits == nil {
						scan.stage(project.Entries, batch.entries[:batch.count])
					}
				} else {
					scan.appendBatch(project, batch)
					project.tree.entriesChanged()
					changed = true
				}
				if batch.index != 0 && scan.mode == treeScanInitial {
					project.index = batch.index
				}
				if scan.mode == treeScanInitial && project == model.activeProjectState() {
					model.quickCount = -1
				}
				if batch.done {
					changed = changed || scan.mode != treeScanChanges
					if batch.err == nil && (!project.treePending || scan.repositories == nil) {
						project.treeRepositories = scan.repositories
					}
					if scan.mode != treeScanInitial && batch.err == nil {
						if batch.edits == nil {
							changed = scan.commit(project) || changed
						} else if len(batch.edits) != 0 {
							project.applyIndexEdits(batch.edits, batch.entries[:batch.count])
							changed = true
						}
						project.index = batch.index
						if project == model.activeProjectState() {
							model.quickRevision++
							changed = changed || model.quickOpen
						}
						if scan.previous != 0 {
							backend, previous := project.backend, scan.previous
							go func() {
								ctx, cancel := context.WithTimeout(context.Background(), time.Second)
								defer cancel()
								_ = backend.CloseIndex(ctx, previous)
							}()
						}
					}
					if batch.err != nil {
						project.Status = batch.err.Error()
						changed = true
					} else {
						project.tree.moved = false
						if scan.mode == treeScanInitial || scan.rowsChanged || len(batch.edits) != 0 {
							project.tree.selection.prune(project.Entries)
						}
					}
					if batch.err == nil && (project.Status == pencodeTreeLoading || project.Status == pencodeTreeReloading) {
						changed = true
						project.Status = ""
						if scan.mode != treeScanInitial {
							project.Status = model.tr("已从磁盘重新加载")
						}
					}
					project.stopScan()
				}
				*batch = pencodeTreeBatch{}
				scan.buffers <- batch
				if project.scan == nil {
					break read
				}
			default:
				break read
			}
		}
		pending = pending || (project.scan != nil && len(scan.results) != 0)
	}
	if changed {
		model.syncActiveProjectFields()
	}
	// Bounded processing may leave results queued for the next frame. Slow
	// filesystem reads need no polling; their worker schedules the next wake.
	if pending && model.app != nil && model.app.WakeAt != nil {
		model.app.WakeAt(time.Now())
	}
	return changed
}
