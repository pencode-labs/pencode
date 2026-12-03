package workbench

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/onix-engine/onix/input"
	"github.com/pencode-labs/pencode/connection"
	"github.com/pencode-labs/pencode/protocol"
)

// HandleFileDrop consumes external files before ordinary editor input.
func (s *Session) HandleFileDrop(dispatch *input.Dispatch) {
	if dispatch.Event.Kind == input.EventFilesDropped {
		s.OpenPaths(dispatch.Event.File)
		dispatch.Consume()
	}
}

// OpenPaths queues native drops, shell arguments and Finder document events.
// Call on the window thread; inputs received before the first scene are retained.
func (s *Session) OpenPaths(paths ...string) {
	for _, name := range paths {
		if name != "" {
			s.externalPaths = append(s.externalPaths, name)
		}
	}
	if s.active != nil && s.active.model.app != nil {
		s.active.model.app.RequestRender()
	}
}

func (s *Session) pollExternalPaths(m *workspaceModel) bool {
	if s.externalJob != nil && !s.externalJob.finished && s.externalJob.ctx.Err() == nil {
		return false
	}
	s.externalJob = nil
	if len(s.externalPaths) == 0 {
		return false
	}
	if s.windowProfile().Remote() {
		m.setWindowOpenError(s.OpenWindow(s.externalPaths))
		clear(s.externalPaths)
		s.externalPaths = nil
		return true
	}
	if s.window != nil && s.window.restore != nil || s.connection != nil && s.connection.busy {
		return false
	}
	name, err := filepath.Abs(s.externalPaths[0])
	s.externalPaths[0] = ""
	s.externalPaths = s.externalPaths[1:]
	if len(s.externalPaths) == 0 {
		s.externalPaths = nil
	}
	if len(s.externalPaths) != 0 && m.app != nil {
		m.app.RequestRender()
	}
	if err == nil {
		job := &fileIOJob{kind: fileOpenExternal, relative: name, project: m.activeProjectState()}
		if p := job.project; p != nil {
			job.root, job.workspace = p.Path, p.workspace.ID
			key := externalTabPath(p.Path, name)
			if p.Files[key] != nil {
				m.selectProjectTab(p, key)
				pinProjectFile(p, key)
				return true
			}
		}
		err = m.submitFileIO(job)
		if err == nil {
			s.externalJob = job
		}
	}
	if err != nil {
		m.setActiveStatus(m.tr("打开文件失败：") + err.Error())
	}
	return true
}

// Keep ordinary explorer keys for files inside the project. Absolute keys
// distinguish external files even when their basenames match an existing tab.
func externalTabPath(root, name string) string {
	relative, err := filepath.Rel(root, name)
	if err == nil && filepath.IsLocal(relative) {
		return filepath.ToSlash(relative)
	}
	return filepath.ToSlash(name)
}

// Editor keys use slashes, including absolute paths on another Windows volume.
func editorFilePath(root, key string) string {
	if filepath.IsAbs(key) {
		return key
	}
	if filepath.IsAbs(root) {
		return filepath.ToSlash(filepath.Join(root, filepath.FromSlash(key)))
	}
	return path.Join(strings.ReplaceAll(root, "\\", "/"), key)
}

func executeExternalOpen(j *fileIOJob) (r fileIOResult) {
	r.job = j
	name, err := filepath.EvalSymlinks(j.relative)
	if err != nil {
		r.err = err
		return
	}
	info, err := os.Stat(name)
	if err != nil {
		r.err = err
		return
	}
	if info.IsDir() {
		r.workspace, r.err = j.backend.OpenWorkspace(j.ctx, name)
		return
	}
	if !info.Mode().IsRegular() {
		r.err = fmt.Errorf("不是普通文件：%s", name)
		return
	}
	root, workspace := j.root, j.workspace
	if root == "" {
		r.workspace, r.err = j.backend.OpenWorkspace(j.ctx, filepath.Dir(name))
		if r.err != nil {
			return
		}
		root, workspace = r.workspace.Path, r.workspace.ID
	}
	r.destination = externalTabPath(root, name)
	r.document, r.content, r.err = j.backend.OpenEditorDocument(j.ctx, workspace, r.destination, protocol.FileMode(r.destination))
	return
}

func (m *workspaceModel) acceptExternalOpen(r *fileIOResult) {
	j := r.job
	if j.ctx.Err() != nil || r.err != nil || j.project != nil && !m.projectLive(j.project) {
		if r.workspace.ID != 0 && m.projectIndex(r.workspace.Path) < 0 {
			m.queueWorkspaceRelease(j.backend, r.workspace.ID)
		}
		if r.err != nil && j.ctx.Err() == nil {
			m.setActiveStatus(m.tr("打开文件失败：") + r.err.Error())
		}
		return
	}
	if r.destination == "" {
		if m.focusOpenProject(connection.Profile{}, r.workspace.Path) {
			if m.projectIndex(r.workspace.Path) < 0 {
				m.queueWorkspaceRelease(j.backend, r.workspace.ID)
			}
		} else {
			m.rememberRecentProject(r.workspace)
			m.acceptWorkspace(j.backend, r.workspace, false)
		}
		return
	}
	if j.project == nil {
		m.acceptWorkspace(j.backend, r.workspace, true)
		j.project = m.activeProjectState()
	}
	if j.project == m.activeProjectState() {
		m.cancelFileOpens()
		m.actions.ui.setEditor(nil)
	}
	j.relative, j.reveal = r.destination, j.project == m.activeProjectState()
	m.acceptFileOpen(r)
}
