package workbench

import (
	"fmt"
	"math"
	"strconv"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/protocol"
)

func (f *openFile) initPage() {
	f.page = protocol.DocumentPage{}
	f.pageDirty, f.pageLoading = false, false
	if f.document != nil {
		f.page = f.document.Page()
	}
}

func (f *openFile) pageEnd() uint64 {
	return f.page.Offset + uint64(f.snapshot().Len())
}

func (m *workspaceModel) requestFilePage(offset uint64, before bool) error {
	f := m.activeFile()
	if f == nil || !f.page.Paged {
		return nil
	}
	if f.document == nil {
		return fmt.Errorf("%s", m.tr("大文件连接已断开，请重新加载"))
	}
	if f.pageLoading || m.fileIOMutating(m.activeProjectState()) {
		return fmt.Errorf("%s", m.tr("请等待文件操作完成"))
	}
	if m.fileIO != nil {
		for _, j := range m.fileIO.pending {
			if j.file == f || j.kind == fileReload && j.project == m.activeProjectState() {
				return fmt.Errorf("%s", m.tr("请等待文件操作完成"))
			}
		}
	}
	j := &fileIOJob{kind: fileReadPage, project: m.activeProjectState(), file: f, document: f.document, relative: f.Path, offset: offset, before: before}
	if err := m.submitFileIO(j); err != nil {
		return err
	}
	f.pageLoading = true
	m.setActiveStatus(m.tr("正在加载分段…"))
	return nil
}

func (m *workspaceModel) acceptFilePage(r *fileIOResult) {
	j, f := r.job, r.job.file
	if !m.fileLive(j.project, j.relative, f) || f.document != j.document {
		return
	}
	f.pageLoading = false
	if r.err != nil {
		m.setProjectStatus(j.project, m.tr("加载分段失败：")+r.err.Error())
		return
	}
	f.page = r.page
	f.pageDirty = f.Dirty
	f.contentSnapshot = snapshotText(r.content)
	f.savedContent = f.contentSnapshot
	f.pencodeEditHistory = pencodeEditHistory{}
	f.editorView = pencodeEditorView{}
	if j.before {
		f.editorView.caret = f.snapshot().Runes()
		f.editorView.anchor = f.editorView.caret
		f.editorView.scrollY = math.MaxFloat32
	}
	m.highlightCache.remove(f)
	if m.activeFile() == f {
		m.findOpen, m.replaceOpen = false, false
		m.clearFindCache()
		m.resetHighlight()
		m.editor.file = nil
		m.editor.needsFocus = true
	}
	m.setProjectStatus(j.project, "")
}

func (m *workspaceModel) renderTextEditorPageState(view *htmlui.View) {
	f := m.activeFile()
	annotationWidth := m.gitAnnotationWidth()
	paged := f != nil && f.page.Paged && m.textEditorActive() && m.actions.ui.editor == nil
	if !paged {
		view.RemoveAttr("editor", "readonly")
	}
	if annotationWidth == 0 && !paged {
		view.RemoveAttr("editor-gutter", "style")
		view.Attr("editor", "style", m.editorStyle)
		return
	}
	width := 74 + annotationWidth
	if paged {
		if f.pageLoading {
			view.Attr("editor", "readonly", "")
		} else {
			view.RemoveAttr("editor", "readonly")
		}
		// Size bounds the number of digits without making the gutter move between pages.
		digits := 1
		for size := f.page.Size + 1; size >= 10; size /= 10 {
			digits++
		}
		width = max(74, 23+foldIconSize+digits*m.settings.FontSize*2/3)
	}
	editor := &m.editor
	if editor.pagedGutterWidth != width || editor.pagedFontSize != m.settings.FontSize {
		size := strconv.Itoa(width) + "px"
		editor.pagedGutterStyle = "width:" + size
		editor.pagedEditorStyle = m.editorStyle + ";left:" + size
		editor.pagedGutterWidth, editor.pagedFontSize = width, m.settings.FontSize
	}
	view.Attr("editor-gutter", "style", editor.pagedGutterStyle)
	view.Attr("editor", "style", editor.pagedEditorStyle)
}

// Cross a page boundary only in response to another wheel gesture at the edge.
// Merely opening a file never reads the next page.
func (m *workspaceModel) updateFilePageWheel(world *module.Content, state *input.State) {
	f := m.activeFile()
	pointer := state.Pointer()
	if f == nil || !f.page.Paged || f.pageLoading || pointer.WheelY == 0 || pointer.WheelX != 0 || f != m.editor.file || !m.textEditorActive() || m.settingsOpen || m.quickOpen || m.findOpen || m.closing.action != pencodeCloseNone || m.fileContext.open || m.languageUI.contextOpen {
		return
	}
	zoom := max(float32(m.settings.Zoom)/100, .01)
	if !m.pointerInsideRefs(world, pointer.X/zoom, pointer.Y/zoom, []string{"editor"}) {
		return
	}
	area, ok := world.Get[engineui.Textarea](m.editor.control)
	value, textOK := world.Get[scene.Text2D](m.editor.text)
	link, linkOK := world.Get[htmlui.ControlText](m.editor.text)
	if !ok || !textOK || !linkOK {
		return
	}
	var offset uint64
	backward := pointer.WheelY > 0
	if backward {
		if area.ScrollY > 0 || f.page.Offset == 0 {
			return
		}
		offset = f.page.Offset
	} else {
		height := float32(scene.TextLineCount2D(&value)) * value.LineHeight
		offset = f.pageEnd()
		if area.ScrollY < max(0, height-link.Content.Height)-1 || offset >= f.page.Size {
			return
		}
	}
	if err := m.requestFilePage(offset, backward); err != nil {
		return
	}
	// Returning to the preceding page keeps the viewport at its trailing edge.
	state.ConsumePointerWheel()
	markPencodeRootDirtyByModel(world, m)
}

func (m *workspaceModel) jumpPagedDocument(state *input.State, goos string) bool {
	f := m.activeFile()
	if f == nil || !f.page.Paged || m.editor.file != f || m.fontResources == nil || !m.textEditorActive() {
		return false
	}
	start := state.KeyPressed(input.KeyHome) && state.KeyModifiers(input.KeyHome) == input.ModifierControl
	end := state.KeyPressed(input.KeyEnd) && state.KeyModifiers(input.KeyEnd) == input.ModifierControl
	if goos == "darwin" {
		start = start || state.KeyPressed(input.KeyUp) && state.KeyModifiers(input.KeyUp) == input.ModifierSuper
		end = end || state.KeyPressed(input.KeyDown) && state.KeyModifiers(input.KeyDown) == input.ModifierSuper
	}
	var offset uint64
	switch {
	case end && f.pageEnd() < f.page.Size:
		offset = f.page.Size
	case start && f.page.Offset > 0:
	default:
		return false
	}
	if err := m.requestFilePage(offset, end); err != nil {
		m.setActiveStatus(err.Error())
	}
	markPencodeRootDirtyByModel(m.fontResources, m)
	return true
}
