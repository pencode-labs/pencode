package workbench

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pencode-labs/pencode/peb"
	"github.com/pencode-labs/pencode/protocol"
)

const (
	projectWatchRetryInitial = 100 * time.Millisecond
	projectWatchRetryMax     = 5 * time.Second
	projectWatchFailed       = "文件变化同步失败，将自动重试："
)

type pencodeProjectWatch struct {
	cancel    context.CancelFunc
	errors    chan error
	ready     chan struct{}
	files     [128]protocol.FileEvent
	fileCount int
	mu        sync.Mutex
	pending   atomic.Uint32
	failed    atomic.Bool
	reset     bool
}

func (m *workspaceModel) startProjectWatch(project *pencodeProject) {
	project.stopWatch()
	if project.Loose {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &pencodeProjectWatch{cancel: cancel, errors: make(chan error, 1), ready: make(chan struct{})}
	project.watch = w
	backend, root, wake := project.backend, project.Path, m.backgroundWake()
	subscription := backend.WatchFiles(root)
	var events []protocol.FileEvent
	go w.run(ctx, func(ctx context.Context) (protocol.WorkspaceChange, error) {
		batch, err := subscription.Next(ctx, events[:0])
		if err == nil {
			events = batch.Files
			w.collect(batch)
		}
		return batch.Changes, err
	}, wake)
}

func (w *pencodeProjectWatch) run(ctx context.Context, next func(context.Context) (protocol.WorkspaceChange, error), wake func()) {
	initialized := false
	retryDelay := projectWatchRetryInitial
	defer func() {
		if !initialized {
			close(w.ready)
		}
	}()
	for {
		changes, err := next(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if !initialized {
				close(w.ready)
				initialized = true
			}
			if !w.failed.Swap(true) {
				// Reconcile once on failure, then once after recovery.
				// Repeated retries do not keep rescanning an idle project.
				w.pending.Or(uint32(protocol.WorkspaceTreeChanged | protocol.WorkspaceGitChanged | protocol.WorkspaceRepositoriesChanged))
				select {
				case w.errors <- err:
				default:
				}
				if wake != nil {
					wake()
				}
			}
			if !waitProjectWatchRetry(ctx, retryDelay) {
				return
			}
			retryDelay = min(retryDelay*2, projectWatchRetryMax)
			continue
		}
		if w.failed.Swap(false) {
			// Keep only the latest status if recovery beats the UI frame.
			select {
			case <-w.errors:
			default:
			}
			w.errors <- nil
			if wake != nil {
				wake()
			}
		}
		retryDelay = projectWatchRetryInitial
		if !initialized {
			// The initial scan waits for the native watch to be installed.
			close(w.ready)
			initialized = true
			changes &^= protocol.WorkspaceTreeChanged
		}
		if w.pending.Or(uint32(changes)) == 0 && wake != nil {
			wake()
		}
	}
}

func waitProjectWatchRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (project *pencodeProject) stopWatch() {
	for dir, w := range project.tabWatches {
		w.cancel()
		delete(project.tabWatches, dir)
	}
	if project.watch != nil {
		project.watch.cancel()
		project.watch = nil
	}
	project.treePending = false
}

func (m *workspaceModel) pollProjectWatches() bool {
	changed := false
	for _, project := range m.projects {
		if w := project.watch; w != nil {
			changes := protocol.WorkspaceChange(w.pending.Swap(0))
			var files [128]protocol.FileEvent
			w.mu.Lock()
			count, reset := w.fileCount, w.reset
			copy(files[:], w.files[:count])
			clear(w.files[:count])
			w.fileCount, w.reset = 0, false
			w.mu.Unlock()
			if count != 0 || reset {
				project.sourceControl.history.invalidate(files[:count], reset)
				m.distributeFileChanges(project, files[:count], reset)
			}
			if !project.tree.moved && !reset && count != 0 && changes&protocol.WorkspaceTreeChanged != 0 && changes&(protocol.WorkspaceIgnoreChanged|protocol.WorkspaceRepositoriesChanged) == 0 && !project.watchTreeChanged(files[:count]) {
				changes &^= protocol.WorkspaceTreeChanged
			}
			project.treePending = project.treePending || changes&protocol.WorkspaceTreeChanged != 0
			if changes&protocol.WorkspaceGitChanged != 0 {
				project.sourceControl.RefreshPending = true
			}
			if a := m.editor.git; a != nil && a.query.project == project && (reset || changes&(protocol.WorkspaceGitRefsChanged|protocol.WorkspaceRepositoriesChanged) != 0) {
				a.reload = true
			}
			if changes&protocol.WorkspaceRepositoriesChanged != 0 {
				project.sourceControl.RepositoriesLoaded = false
				project.sourceControl.repositoriesChangedDuringJob = project.sourceControl.Done != nil
			}
			if changes&protocol.WorkspaceTreeChanged != 0 && (reset || changes&(protocol.WorkspaceRepositoriesChanged|protocol.WorkspaceIgnoreChanged) != 0) {
				project.treeRepositories = nil
			}
			select {
			case err := <-w.errors:
				if err != nil {
					m.setProjectStatus(project, projectWatchFailed+err.Error())
					changed = true
				} else if strings.HasPrefix(project.Status, projectWatchFailed) {
					m.setProjectStatus(project, "")
					changed = true
				}
			default:
			}
		}
		m.pollLocalTabWatches(project)
		m.reloadExternalFiles(project)
		// Never restart a scan in flight. Keep one follow-up snapshot instead.
		if project.treePending && project.scan == nil && (!m.quickOpen || project.tree.moved) {
			project.treePending = false
			m.startProjectScan(project, treeScanChanges)
		}
	}
	return changed
}

// Atomic replacement can report Created for a file already in the explorer.
// Only structural changes and ignore rules require another directory snapshot.
func (project *pencodeProject) watchTreeChanged(files []protocol.FileEvent) bool {
	for _, event := range files {
		name := event.Path[strings.LastIndexByte(event.Path, '/')+1:]
		if name == ".gitignore" || name == ".git" || event.Directory || event.Op&(protocol.FileRemoved|protocol.FileRenamed) != 0 {
			return true
		}
		if event.Op&protocol.FileCreated == 0 {
			continue
		}
		found := false
		for _, entry := range project.Entries {
			if entry.Path == event.Path {
				found = !entry.IsDir
				break
			}
		}
		if !found {
			return true
		}
	}
	return false
}

func (w *pencodeProjectWatch) collect(batch protocol.FileChanges) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reset = w.reset || batch.Reset
	for _, file := range batch.Files {
		found := false
		for i := range w.fileCount {
			if w.files[i].Path == file.Path {
				w.files[i].Op |= file.Op
				w.files[i].Directory = w.files[i].Directory || file.Directory
				found = true
				break
			}
		}
		if found {
			continue
		}
		if w.fileCount == len(w.files) {
			w.reset = true
			continue
		}
		w.files[w.fileCount] = file
		w.fileCount++
	}
}

func (m *workspaceModel) distributeFileChanges(project *pencodeProject, files []protocol.FileEvent, reset bool) {
	m.refreshProjectLanguageOptions(project.Path, files, reset)
	for _, file := range project.Files {
		if file.untitled() {
			continue
		}
		if reset {
			file.externalChanged = true
			continue
		}
		for _, event := range files {
			if event.Path == file.Path || event.Directory && strings.HasPrefix(file.Path, event.Path+"/") {
				file.externalChanged = true
				break
			}
		}
	}
	sessions := m.projectActions(project).sessions
	if len(sessions) == 0 && len(m.customDocuments) == 0 {
		return
	}
	var events [128]peb.FileEvent
	for i, file := range files {
		events[i] = peb.FileEvent{Path: file.Path, Op: peb.FileOperation(file.Op), Directory: file.Directory}
	}
	batch := peb.FileChanges{Root: project.Path, Reset: reset, Files: events[:len(files)]}
	for _, session := range sessions {
		if session != nil {
			session.NotifyFiles(batch)
		}
	}
	for _, document := range m.customDocuments {
		if document.project == project && document.process != nil {
			document.process.NotifyFiles(batch)
		}
	}
}

func (m *workspaceModel) reloadExternalFiles(project *pencodeProject) {
	if m.fileIO != nil {
		for _, job := range m.fileIO.pending {
			if job.project == project || job.target == project {
				return
			}
		}
	}
	var job *fileIOJob
	for _, name := range project.Tabs {
		file := project.Files[name]
		if file == nil || !file.externalChanged {
			continue
		}
		if file.Dirty {
			continue
		}
		document := m.customDocuments[file]
		if document != nil && document.busy() {
			// A pending editor reply can still contain the user's first edit.
			continue
		}
		file.externalChanged = false
		mode := file.openMode()
		if mode == protocol.DocumentFile && document == nil && m.fileEditor(file) != &pencodeImageEditor {
			continue
		}
		if job == nil {
			job = &fileIOJob{kind: fileReload, project: project, workspace: project.workspace.ID, external: true}
		}
		job.reload = append(job.reload, fileReloadResult{file: file, relative: name, before: file.content(), previous: file.document, mode: mode})
	}
	if job != nil {
		if err := m.submitFileIO(job); err != nil {
			for _, item := range job.reload {
				item.file.externalChanged = true
			}
			m.setProjectStatus(project, err.Error())
		}
	}
}
