package workbench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"time"

	"github.com/onix-engine/onix/text/piecetree"
	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/lsp"
	"github.com/pencode-labs/pencode/peb"
	"github.com/pencode-labs/pencode/protocol"
)

type fileIOKind uint8

const (
	fileOpenWorkspace fileIOKind = iota
	fileOpen
	fileSave
	fileCreate
	fileToolOptions
	fileSaveUntitled
	fileRemove
	fileRename
	fileTransfer
	fileImport
	fileHistoryRestore
	fileHistoryList
	fileGitHistory
	fileReload
	fileCloseWorkspace
	fileLanguageEdit
	fileSearchReplace
	fileRestore
	fileReopenText
	fileReadPage
	fileOpenExternal
	fileImagePreview
	fileUntitledWorkspace
	fileAttachment
)
const fileIOCapacity = 32

type fileMove struct {
	file     *openFile
	document *client.Document
	relative string
}
type fileResource struct {
	path  string
	moves []fileMove
}
type fileReloadResult struct {
	err                       error
	file                      *openFile
	document, previous        *client.Document
	relative, before, content string
	mode                      protocol.DocumentMode
	retired                   bool
}

type browserUpload struct {
	write     func(*client.Upload) error
	directory bool
}

// Jobs contain immutable inputs. Project/file pointers are identity tokens;
// only the foreground may dereference them. The worker owns returned handles.
type fileIOJob struct {
	restore                                    *pencodeProjectState
	err                                        error
	ctx                                        context.Context
	backend                                    *client.Client
	language                                   *languageEditPlan
	searchReplace                              *folderReplacePlan
	cancel                                     context.CancelFunc
	project, target, initiator                 *pencodeProject
	navigation                                 *fileNavigation
	gitHistory                                 *gitHistoryQuery
	file                                       *openFile
	imageDocument                              *pencodeCustomDocument
	attachment                                 *extensionUpload
	document                                   *client.Document
	version                                    protocol.FileVersion
	text, baseline                             piecetree.Snapshot
	root, relative, destination, content       string
	resources                                  []fileResource
	cutClipboard                               []string
	reload                                     []fileReloadResult
	imports                                    []string
	browserFiles                               []browserUpload
	workspace, targetWorkspace                 uint64
	id                                         uint64
	offset                                     uint64
	mode                                       protocol.DocumentMode
	preview, reveal, directory, cut, duplicate bool
	kind                                       fileIOKind
	finished                                   bool
	external                                   bool
	overwrite                                  bool
	upload                                     bool
	before                                     bool
}
type fileNavigation struct {
	selection       *lsp.Range
	searchMatch     *protocol.TextMatch
	encoding        lsp.PositionEncoding
	query           string
	digest          string
	origin          pencodeNavigationLocation
	line            int
	view            pencodeEditorView
	navigationIndex int
	history         bool
	restore         bool
}
type fileIOResult struct {
	err                  error
	job                  *fileIOJob
	image                *pencodeImageResult
	document             *client.Document
	gitHistory           *gitHistoryResult
	moveErrors           map[*client.Document]error
	workspace            protocol.Workspace
	content, destination string
	versions             []protocol.FileVersion
	reload               []fileReloadResult
	completed            []string
	page                 protocol.DocumentPage
	importIndex          int
	importConflict       bool
	importDirectory      bool
	historyMore          bool
	external             bool
}

func (r *fileIOResult) release() {
	if r.job.language != nil {
		r.job.language.release()
	}
	if r.document != nil {
		r.document.Release()
		r.document = nil
	}
	for i := range r.reload {
		if r.reload[i].document != nil {
			r.reload[i].document.Release()
			r.reload[i].document = nil
		}
	}
}

type pencodeFileIO struct {
	ctx     context.Context
	cancel  context.CancelFunc
	jobs    chan *fileIOJob
	results chan fileIOResult
	done    chan struct{}
	pending map[uint64]*fileIOJob // foreground only
	next    uint64
}

func newFileIO(wake func()) *pencodeFileIO {
	ctx, cancel := context.WithCancel(context.Background())
	q := &pencodeFileIO{ctx: ctx, cancel: cancel, jobs: make(chan *fileIOJob, fileIOCapacity+32), results: make(chan fileIOResult, fileIOCapacity), done: make(chan struct{}), pending: make(map[uint64]*fileIOJob)}
	go func() {
		defer close(q.done)
		defer func() {
			for {
				select {
				case <-q.jobs:
				default:
					return
				}
			}
		}()
		defer func() {
			for {
				select {
				case r := <-q.results:
					r.release()
				default:
					return
				}
			}
		}()
		for {
			var job *fileIOJob
			select {
			case <-ctx.Done():
				return
			case job = <-q.jobs:
			}
			r := executeFileIO(job)
			if job.kind == fileCloseWorkspace {
				continue
			}
			select {
			case <-ctx.Done():
				r.release()
				return
			case q.results <- r:
				if wake != nil {
					wake()
				}
			}
		}
	}()
	return q
}
func executeFileIO(j *fileIOJob) (r fileIOResult) {
	r.job = j
	if r.err = j.ctx.Err(); r.err != nil {
		return
	}
	switch j.kind {
	case fileHistoryList:
		r.versions, r.historyMore, r.err = j.backend.FileHistory(j.ctx, j.root, j.relative, j.directory, j.version)
	case fileGitHistory:
		r.gitHistory, r.err = executeGitHistory(j)
	case fileHistoryRestore:
		r.err = j.backend.RestoreFileHistory(j.ctx, j.root, j.version)
	case fileImagePreview:
		r.image, r.err = executeImagePreview(j)
	case fileOpenExternal:
		return executeExternalOpen(j)
	case fileCloseWorkspace:
		ctx, cancel := context.WithTimeout(j.ctx, time.Second)
		defer cancel()
		r.err = j.backend.CloseWorkspace(ctx, j.workspace)
	case fileOpenWorkspace, fileUntitledWorkspace:
		r.workspace, r.err = j.backend.OpenWorkspace(j.ctx, j.root)
	case fileOpen, fileReopenText:
		workspace := j.workspace
		if workspace == 0 {
			var w protocol.Workspace
			w, r.err = j.backend.OpenWorkspace(j.ctx, j.root)
			workspace = w.ID
		}
		if r.err == nil {
			r.document, r.content, r.err = j.backend.OpenEditorDocument(j.ctx, workspace, j.relative, j.mode)
		}
	case fileReadPage:
		r.content, r.page, r.err = j.document.ReadPage(j.ctx, j.offset, j.before)
	case fileSave:
		document := j.document
		if document == nil {
			var workspace protocol.Workspace
			workspace, r.err = j.backend.OpenWorkspace(j.ctx, j.root)
			if r.err != nil {
				return
			}
			var saved string
			document, saved, r.err = j.backend.OpenEditorDocument(j.ctx, workspace.ID, j.relative, j.mode)
			if r.err != nil {
				return
			}
			r.document = document
			if document == nil {
				r.err = fmt.Errorf("文件不再是支持的文本文件，请重新打开")
				return
			}
			if !snapshotText(saved).Equal(j.baseline) {
				r.err = &protocol.Error{Code: protocol.Conflict, Message: "文件已被其他程序修改，请先比较或重新加载"}
				return
			}
			document.Update(piecetree.Snapshot{}, j.text, -1, 0, 0)
		}
		r.err = document.SaveSnapshot(j.ctx, j.text)
	case fileSaveUntitled:
		r.document, r.err = j.backend.CreateDocument(j.ctx, j.workspace, j.destination, j.text)
	case fileToolOptions:
		r.document, r.content, r.err = openOrCreateToolOptions(j)
	case fileCreate:
		r.err = j.backend.Create(j.ctx, j.workspace, j.destination, j.directory)
	case fileRemove, fileRename, fileTransfer:
		r.executeResources()
	case fileImport, fileAttachment:
		for i, source := range j.imports {
			r.importIndex = i
			overwrite := j.overwrite && i == 0
			if j.upload {
				var write func(*client.Upload) error
				if j.browserFiles != nil {
					write = j.browserFiles[i].write
				}
				if j.kind == fileAttachment {
					var name string
					name, r.err = j.backend.UploadAttachment(j.ctx, j.workspace, source, write)
					if r.err == nil {
						r.completed = append(r.completed, name)
					}
				} else {
					r.err = j.backend.Upload(j.ctx, j.workspace, source, j.destination, overwrite, write)
				}
			} else {
				_, r.err = j.backend.Import(j.ctx, j.workspace, source, j.destination, overwrite)
			}
			if r.err != nil {
				// A file replacing a folder removes it, while two folders merge.
				if conflict, ok := errors.AsType[*protocol.Error](r.err); ok && conflict.Code == protocol.Conflict && j.kind == fileImport {
					r.importConflict = true
					if j.browserFiles != nil {
						r.importDirectory = j.browserFiles[i].directory
					} else if info, err := os.Lstat(source); err == nil {
						r.importDirectory = info.IsDir()
					}
				}
				break
			}
		}
	case fileLanguageEdit:
		r.err = executeLanguageEdit(j)
	case fileSearchReplace:
		r.err = executeFolderReplace(j)
	case fileReload:
		r.reload = j.reload
		r.external = j.external
		for i := range r.reload {
			item := &r.reload[i]
			if item.previous != nil {
				item.previous.Close()
			}
			item.retired = true
			item.document, item.content, item.err = j.backend.OpenEditorDocument(j.ctx, j.workspace, item.relative, item.mode)
			if j.ctx.Err() != nil {
				r.err = j.ctx.Err()
				return
			}
		}
	case fileRestore:
		for _, tab := range j.restore.Tabs {
			if j.ctx.Err() != nil {
				break
			}
			document, content, err := j.backend.OpenEditorDocument(j.ctx, j.workspace, tab.Path, restoredFileMode(tab))
			r.reload = append(r.reload, fileReloadResult{relative: tab.Path, document: document, content: content, err: err})
		}
	}
	return
}

func (r *fileIOResult) executeResources() {
	j := r.job
	r.completed = make([]string, 0, len(j.resources))
	workspace := j.workspace
	if j.kind == fileTransfer {
		workspace = j.targetWorkspace
	}
	for _, resource := range j.resources {
		destination := ""
		switch j.kind {
		case fileRemove:
			r.err = j.backend.Remove(j.ctx, j.workspace, resource.path)
		case fileRename:
			destination = j.destination
			r.err = j.backend.Rename(j.ctx, j.workspace, resource.path, destination)
		case fileTransfer:
			destination, r.err = j.backend.Transfer(j.ctx, j.workspace, workspace, resource.path, j.destination, j.cut, j.duplicate)
		}
		if r.err != nil {
			if len(j.resources) > 1 {
				r.err = fmt.Errorf("%s: %w", resource.path, r.err)
			}
			return
		}
		r.completed = append(r.completed, destination)
		if j.project == j.target && resource.path == destination {
			continue
		}
		for _, move := range resource.moves {
			if move.document == nil {
				continue
			}
			next := destination + move.relative[len(resource.path):]
			if err := move.document.Move(j.ctx, workspace, next); err != nil {
				if r.moveErrors == nil {
					r.moveErrors = make(map[*client.Document]error)
				}
				r.moveErrors[move.document] = err
			}
		}
	}
}
func (m *workspaceModel) submitFileIO(j *fileIOJob) error {
	if !m.backendConnected() {
		return fmt.Errorf("%s", m.tr("工作区服务未连接，请等待连接恢复"))
	}
	if m.fileIO == nil {
		m.fileIO = newFileIO(m.backgroundWake())
	}
	q := m.fileIO
	if len(q.pending) >= fileIOCapacity {
		return fmt.Errorf("%s", m.tr("文件任务队列已满，请稍后重试"))
	}
	j.upload = j.kind == fileAttachment || j.kind == fileImport && (!m.session.LocalWindow() || j.browserFiles != nil)
	if j.upload {
		// Bound each upload request independently so large drops can keep progressing.
		j.ctx, j.cancel = context.WithCancel(q.ctx)
	} else {
		j.ctx, j.cancel = context.WithTimeout(q.ctx, 30*time.Second)
	}
	q.next++
	j.id = q.next
	j.backend = m.backend
	j.initiator = m.activeProjectState()
	q.pending[j.id] = j
	q.jobs <- j // pending includes queued, running and unaccepted results; capacity is reserved above.
	return nil
}
func (m *workspaceModel) stopFileIO() {
	m.folderSearch.replacing = false
	if m.fileIO != nil {
		m.fileIO.cancel()
		for _, j := range m.fileIO.pending {
			if (j.kind == fileHistoryList || j.kind == fileGitHistory) && j.project.sourceControl.history.loading == j {
				j.project.sourceControl.history.loading = nil
				j.project.sourceControl.history.refresh = true
			}
			if j.attachment != nil {
				j.attachment.finish(j.id, nil, context.Canceled)
			}
			if j.language != nil {
				j.language.finish(fmt.Errorf("%s", m.tr("文件任务已取消，编辑未应用")))
			}
		}
		clear(m.fileIO.pending)
		m.fileIO = nil
	}
}
func (m *workspaceModel) cancelProjectFileIO(p *pencodeProject) {
	if m.fileIO == nil {
		return
	}
	for _, j := range m.fileIO.pending {
		if j.project == p || j.target == p {
			j.cancel()
		}
	}
}
func (m *workspaceModel) fileIOMutating(p *pencodeProject) bool {
	if m.fileIO != nil {
		for _, j := range m.fileIO.pending {
			if (j.project == p || j.target == p) && (j.kind >= fileCreate && j.kind <= fileHistoryRestore || j.kind == fileSearchReplace) {
				return true
			}
		}
	}
	return false
}
func (m *workspaceModel) projectLive(p *pencodeProject) bool {
	if p == nil {
		return false
	}
	for _, current := range m.projects {
		if current == p {
			return true
		}
	}
	return false
}
func (m *workspaceModel) fileLive(p *pencodeProject, relative string, f *openFile) bool {
	if p == nil {
		return m.files[relative] == f
	}
	return m.projectLive(p) && p.Files[relative] == f
}
func (m *workspaceModel) pollFileIO() bool {
	q := m.fileIO
	if q == nil {
		return false
	}
	changed := false
	// Bound reconciliation work per frame as well as the queue itself.
	for range 4 {
		select {
		case r := <-q.results:
			j := r.job
			delete(q.pending, j.id)
			j.finished, j.err = true, r.err
			structural := j.kind != fileSave || m.closing.action != pencodeCloseNone
			if j.kind == fileReload && r.external && r.err == nil && m.closing.action == pencodeCloseNone {
				structural = false
				for _, item := range r.reload {
					if item.err != nil || item.file == nil || !item.file.text() || m.customDocuments[item.file] != nil || item.before != item.content || item.file.content() != item.before {
						structural = true
						break
					}
				}
			}
			changed = changed || structural
			if j.backend != m.backend {
				j.cancel()
				r.release()
				continue
			}
			m.acceptFileIO(&r)
			j.cancel()
			r.release()
			m.finishFileClose()
			if !structural {
				m.refreshRegion(m.fontResources, pencodeRefreshSave)
			}
		default:
			return changed
		}
	}
	if m.app != nil && m.app.RequestRender != nil {
		m.app.RequestRender()
	}
	return changed
}
func (m *workspaceModel) acceptFileIO(r *fileIOResult) {
	j := r.job
	if j.kind == fileOpenExternal {
		m.acceptExternalOpen(r)
		return
	}
	if j.kind == fileSearchReplace {
		m.acceptFolderReplace(r)
		return
	}
	if j.kind == fileOpenWorkspace || j.kind == fileUntitledWorkspace {
		if r.err != nil {
			m.setActiveStatus(m.tr("打开项目失败：") + r.err.Error())
			return
		}
		if j.kind == fileUntitledWorkspace {
			m.acceptWorkspace(j.backend, r.workspace, true)
			m.newUntitled()
			return
		}
		m.rememberRecentProject(r.workspace)
		m.acceptWorkspace(j.backend, r.workspace, false)
		return
	}
	if j.kind == fileLanguageEdit {
		m.acceptLanguageEdit(r)
		return
	}
	if j.project != nil && !m.projectLive(j.project) {
		if j.target != nil && m.projectLive(j.target) {
			m.startProjectScan(j.target, treeScanChanges)
		}
		return
	}
	switch j.kind {
	case fileHistoryList, fileHistoryRestore, fileGitHistory:
		m.acceptLocalHistory(r)
	case fileAttachment:
		j.attachment.finish(j.id, r.completed, r.err)
	case fileImagePreview:
		m.acceptImagePreview(r)
	case fileOpen:
		m.acceptFileOpen(r)
	case fileToolOptions:
		if j.project == m.activeProjectState() || r.err != nil {
			m.acceptFileOpen(r)
		}
	case fileReadPage:
		m.acceptFilePage(r)
	case fileReopenText:
		m.acceptTextEditor(r)
	case fileSave, fileSaveUntitled:
		m.acceptFileSave(r)
	case fileReload:
		m.acceptFileReload(r)
	case fileRestore:
		m.acceptProjectRestore(r)
	default:
		m.acceptResourceIO(r)
	}
}
func (m *workspaceModel) requestFileOpen(p *pencodeProject, relative string, preview, reveal bool, navigation *fileNavigation) error {
	if navigation != nil && navigation.origin.path == "" {
		navigation.origin = m.navigationLocation()
	}
	before := m.selectionSnapshot()
	m.actions.ui.setEditor(nil)
	if p != nil && !m.projectLive(p) {
		return fmt.Errorf("%s", m.tr("项目已关闭"))
	}
	if m.fileIOMutating(p) {
		return fmt.Errorf("%s", m.tr("请等待文件操作完成"))
	}
	m.cancelFileOpens()
	files := m.files
	if p != nil {
		files = p.Files
	}
	if f := files[relative]; f != nil {
		if p != nil {
			selectProjectFile(p, relative, preview)
			if reveal {
				m.selectAndRevealProjectFile(p)
			}
			m.syncActiveProjectFields()
		} else {
			m.activePath = relative
		}
		m.finishFileNavigation(p, f, navigation)
		m.refreshFileSelection(before)
		return nil
	}
	j := &fileIOJob{kind: fileOpen, mode: protocol.FileMode(relative), project: p, relative: relative, preview: preview, reveal: reveal, navigation: navigation, root: m.projectPath}
	if p != nil {
		j.workspace = p.workspace.ID
		j.root = p.Path
	}
	if err := m.submitFileIO(j); err != nil {
		return err
	}
	if p != nil && p.restoring != nil {
		p.ActivePath = relative
	}
	m.setProjectStatus(p, m.tr("正在打开 ")+path.Base(relative)+"…")
	return nil
}
func (m *workspaceModel) acceptFileOpen(r *fileIOResult) {
	j := r.job
	// A cancelled open may have completed on the server, so check the intent,
	// not just its error; never resurrect a closed tab or steal a later selection.
	if j.ctx.Err() == context.Canceled || j.navigation != nil && j.navigation.history && (!m.quickOpen || m.quickQuery != j.navigation.query) {
		return
	}
	if r.err != nil {
		m.setProjectStatus(j.project, m.tr("打开文件失败：")+r.err.Error())
		return
	}
	if j.project != nil {
		p := j.project
		if p.Files[j.relative] != nil {
			selectProjectFile(p, j.relative, j.preview)
			if j.reveal {
				m.selectAndRevealProjectFile(p)
			}
			m.syncActiveProjectFields()
			m.finishFileNavigation(p, p.Files[j.relative], j.navigation)
			return
		}
		if j.preview && p.PreviewPath != "" {
			m.highlightCache.retainPreview(p.Files[p.PreviewPath])
		}
		acceptProjectFile(p, j.relative, j.preview, r.document, r.content)
		m.highlightCache.restorePreview(p.Files[j.relative])
		r.document = nil
		if j.reveal {
			m.selectAndRevealProjectFile(p)
		}
		m.syncActiveProjectFields()
		if !j.reveal {
			m.revealProject, m.revealPath = nil, ""
		}
		m.finishFileNavigation(p, p.Files[j.relative], j.navigation)
	} else {
		if m.files == nil {
			m.files = make(map[string]*openFile)
		}
		if m.files[j.relative] != nil {
			return
		}
		f := &openFile{document: r.document, Path: j.relative, Name: path.Base(j.relative), contentSnapshot: snapshotText(r.content), savedContent: snapshotText(r.content), unsupported: r.document == nil}
		f.initPage()
		r.document = nil
		m.files[j.relative] = f
		m.tabs = appendFileTab(m.tabs, f)
		m.activePath = j.relative
		m.finishFileNavigation(nil, f, j.navigation)
	}
	m.status = ""
}
func (m *workspaceModel) finishFileNavigation(p *pencodeProject, f *openFile, n *fileNavigation) {
	if n == nil || f == nil {
		return
	}
	m.showEditor()
	m.actions.ui.setEditor(nil)
	if n.restore {
		h := &m.navigation
		if n.origin.project != p {
			// The destination keeps its own history indices.
			for i := len(h.entries) - 1; i >= 0; i-- {
				entry := h.entries[i]
				if entry.project == p && entry.path == f.Path && entry.view == n.view {
					h.index = i
					break
				}
			}
		} else {
			if n.origin.path != "" {
				h.entries[h.index] = n.origin
			}
			h.index = n.navigationIndex
		}
		f.editorView = n.view
		m.editor.navigationPaint.mark(f, n.view.caret, n.view.caret)
		m.quickFocusEditor, m.quickTargetLine = false, 0
		m.editor.needsFocus = true
		if m.languages != nil {
			m.languages.panel.navigate = nil
		}
		m.folderSearch.navigate = nil
		return
	}
	if n.searchMatch != nil {
		m.finishSearchNavigation(p, f, n)
		return
	}
	if n.history {
		m.finishQuickOpen(p, f.Path)
	}
	m.quickFocusEditor = true
	m.quickTargetLine = n.line
	if n.selection != nil {
		offset, err := lsp.OffsetAt(f.content(), n.selection.Start, n.encoding)
		if err != nil {
			m.setProjectStatus(p, err.Error())
			return
		}
		end, err := lsp.OffsetAt(f.content(), n.selection.End, n.encoding)
		if err != nil || end < offset {
			end = offset
		}
		if m.languages != nil {
			m.languages.panel.navigate = f
			m.languages.panel.offset = offset
			m.languages.panel.endOffset = end
		}
		view := pencodeEditorView{caret: f.snapshotBuffer().RuneOffset(offset), anchor: f.snapshotBuffer().RuneOffset(end)}
		m.recordNavigation(n.origin, pencodeNavigationLocation{p, f.Path, view})
	} else if n.line > 0 {
		caret := pencodeLineCaret(f.content(), n.line)
		m.recordNavigation(n.origin, pencodeNavigationLocation{p, f.Path, pencodeEditorView{caret: caret, anchor: caret}})
	}
}
func (m *workspaceModel) requestFileSave(p *pencodeProject, f *openFile) (*fileIOJob, error) {
	if f == nil {
		return nil, fmt.Errorf("%s", m.tr("没有打开的文件"))
	}
	if f.untitled() {
		return nil, fmt.Errorf("%s", m.tr("请输入文件路径"))
	}
	if f.pageLoading {
		return nil, fmt.Errorf("%s", m.tr("请等待分段加载完成"))
	}
	if f.page.Paged && f.document == nil {
		return nil, fmt.Errorf("%s", m.tr("大文件连接已断开，请恢复连接后重新加载"))
	}
	if !f.text() {
		return nil, fmt.Errorf("%s", m.tr("当前编辑工具不支持保存二进制文件"))
	}
	if m.fileIOMutating(p) {
		return nil, fmt.Errorf("%s", m.tr("请等待文件操作完成"))
	}
	if m.fileIO != nil {
		for _, j := range m.fileIO.pending {
			if j.kind == fileReload && j.project == p {
				return nil, fmt.Errorf("%s", m.tr("请等待重新加载完成"))
			}
			if j.kind == fileSave && j.file == f {
				if j.text.Equal(f.snapshot()) {
					return j, nil
				}
				return nil, fmt.Errorf("%s", m.tr("该文件正在保存，新更改保留在编辑器中，请稍后再保存"))
			}
		}
	}
	j := &fileIOJob{kind: fileSave, mode: f.openMode(), project: p, file: f, document: f.document, relative: f.Path, root: m.projectPath, text: f.snapshot(), baseline: f.savedContent}
	if p != nil {
		j.root = p.Path
		j.workspace = p.workspace.ID
	}
	if err := m.submitFileIO(j); err != nil {
		return nil, err
	}
	m.prepareLanguageSave(f)
	m.setProjectStatus(p, m.tr("正在保存 ")+f.Name+"…")
	return j, nil
}
func (m *workspaceModel) acceptFileSave(r *fileIOResult) {
	j := r.job
	if !m.fileLive(j.project, j.relative, j.file) {
		return
	}
	f := j.file
	if r.err == nil {
		if j.kind == fileSaveUntitled {
			m.nameUntitled(j)
		}
		if r.document != nil {
			if f.document == nil {
				f.document = r.document
				r.document = nil
				f.document.Update(piecetree.Snapshot{}, f.snapshot(), -1, 0, 0)
			}
		}
		f.pageDirty = false
		f.savedContent = j.text
		f.Dirty = !f.snapshot().Equal(j.text)
		f.saveRevision++
		if j.project != nil {
			j.project.sourceControl.history.invalidate([]protocol.FileEvent{{Path: f.Path}}, false)
		}
		m.syncDebugBreakpoints(j.project, f)
		if f.Path == pencodeDebugConfigPath && j.project == m.activeProjectState() {
			m.loadDebugConfigs()
		}
		m.setProjectStatus(j.project, m.tr("已保存 ")+f.Name)
		m.syncLanguageDocuments()
	} else {
		m.setProjectStatus(j.project, fmt.Sprintf(m.tr("保存 %s 失败：%v"), f.Name, r.err))
	}
	if m.closing.saveID == j.id {
		m.closing.saveID = 0
		if r.err != nil {
			m.closing.error = r.err.Error()
		} else if f.Dirty {
			m.closing.error = m.tr("保存期间内容已改变，请再次保存")
		} else {
			m.resolveClose(false)
		}
	}
}
func (m *workspaceModel) acceptFileReload(r *fileIOResult) {
	p := r.job.project
	changed := !r.external
	for i := range r.reload {
		item := &r.reload[i]
		if p.Files[item.relative] != item.file {
			continue
		}
		f := item.file
		if !item.retired {
			continue
		}
		if f.document == item.previous {
			f.document = nil
		}
		document := m.customDocuments[f]
		if r.external && (f.Dirty || document != nil && document.busy()) {
			f.externalChanged = true
			continue
		}
		if f.content() != item.before {
			m.setProjectStatus(p, m.tr("重新加载期间内容已改变，保留当前编辑"))
			continue
		}
		if item.err != nil {
			m.setProjectStatus(p, m.tr("重新加载失败：")+item.err.Error())
			continue
		}
		f.closeDocument()
		f.document = item.document
		f.initPage()
		f.unsupported = item.document == nil
		f.editorGeneration = 0
		item.document = nil
		if document != nil {
			if document.provider == &pencodeImageEditor {
				// An unchanged SVG can keep its current zoom and pan.
				if !r.external || !f.text() || item.content != document.content {
					document.close()
					delete(m.customDocuments, f)
				}
			} else if !f.text() && document.process != nil {
				// Path-based viewers have no host text to compare for changes.
				document.enqueue(peb.EditorEvent{Kind: "documentchange"})
				document.dispatch()
			}
		}
		if r.external && f.content() == item.content {
			continue
		}
		changed = true
		m.highlightCache.remove(f)
		start, oldEnd, newEnd, _ := pencodeChangedRange(f.content(), item.content)
		m.rebaseDebugBreakpoints(p, f, snapshotText(item.content), start, oldEnd, newEnd)
		f.contentSnapshot = snapshotText(item.content)
		f.savedContent = f.contentSnapshot
		f.Dirty = false
		f.pencodeEditHistory = pencodeEditHistory{}
		m.syncDebugBreakpoints(p, f)
	}
	if changed {
		m.resetHighlight()
	}
	m.syncActiveProjectFields()
	m.syncLanguageDocuments()
}

func (m *workspaceModel) cancelFileOpens() {
	if m.fileIO != nil {
		for _, j := range m.fileIO.pending {
			if j.kind == fileOpen {
				j.cancel()
			}
		}
	}
}
func (m *workspaceModel) cancelFileOpen(p *pencodeProject, relative string) {
	if m.fileIO != nil {
		for _, j := range m.fileIO.pending {
			if (j.kind == fileOpen || j.kind == fileReopenText) && j.project == p && j.relative == relative {
				j.cancel()
			}
		}
	}
}

// Cleanup shares the ordered worker: closing and immediately reopening a root
// must not let an old CloseWorkspace invalidate the new project's handle.
func (m *workspaceModel) releaseProjectWorkspace(p *pencodeProject) {
	m.queueWorkspaceRelease(p.backend, p.workspace.ID)
}
func (m *workspaceModel) queueWorkspaceRelease(backend *client.Client, workspace uint64) {
	if backend == nil || workspace == 0 {
		return
	}
	if m.fileIO == nil {
		m.fileIO = newFileIO(m.backgroundWake())
	}
	q := m.fileIO
	q.jobs <- &fileIOJob{kind: fileCloseWorkspace, backend: backend, workspace: workspace, ctx: q.ctx}
}

func (m *workspaceModel) fileCloseBlocked(action pencodeCloseAction, p *pencodeProject) bool {
	if m.fileIO != nil {
		for _, j := range m.fileIO.pending {
			if j.kind >= fileCreate && j.kind <= fileHistoryRestore && (action == pencodeCloseWindow || j.project == p || j.target == p) {
				return true
			}
		}
	}
	return false
}
func (m *workspaceModel) finishFileClose() {
	r := m.fileClose
	if r.action == pencodeCloseNone || m.fileCloseBlocked(r.action, r.project) {
		return
	}
	m.fileClose = pencodeCloseRequest{}
	if r.editorTabs != nil {
		m.beginEditorClose(r)
		return
	}
	switch r.action {
	case pencodeCloseTab:
		if r.project != nil {
			m.closeProjectTab(r.project, r.path)
		} else {
			m.closeTab(r.path)
		}
	case pencodeCloseProject:
		m.closeProject(r.project)
	case pencodeCloseOtherTabs, pencodeCloseRightTabs, pencodeCloseSavedTabs, pencodeCloseAllTabs:
		m.closeProjectTabs(r.action, r.project, r.path)
	case pencodeCloseWindow:
		if m.requestWindowClose() && m.app != nil {
			m.app.RequestClose()
		}
	}
}

func (m *workspaceModel) requestFileReload(p *pencodeProject, cleanOnly bool) error {
	if m.fileIO != nil {
		for _, job := range m.fileIO.pending {
			if job.project == p || job.target == p {
				return fmt.Errorf("%s", m.tr("请等待文件操作完成后重新加载"))
			}
		}
	}
	job := &fileIOJob{kind: fileReload, project: p, workspace: p.workspace.ID}
	for _, relative := range p.Tabs {
		if f := p.Files[relative]; f != nil && !f.untitled() && (!cleanOnly || !f.Dirty) {
			job.reload = append(job.reload, fileReloadResult{file: f, relative: relative, before: f.content(), previous: f.document, mode: f.openMode()})
		}
	}
	return m.submitFileIO(job)
}
