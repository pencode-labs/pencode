package workbench

import (
	"context"
	"encoding/base64"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/input"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/internal/clipboard"
	"github.com/pencode-labs/pencode/peb"
)

func readClipboardImage() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return clipboard.ReadImage(ctx)
}

func readClipboardFiles() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	return clipboard.ReadFiles(ctx)
}

func (s *pencodeExtensionSurface) interceptPaste(state *input.State, readFiles func() ([]string, error), readImage func() ([]byte, error)) bool {
	if !s.model.commandMatches("editor-paste", state, runtime.GOOS) {
		return false
	}
	return s.pasteClipboard(state, s.model.fontResources.FocusedControl(), readFiles, readImage)
}

func (s *pencodeExtensionSurface) pasteClipboard(state *input.State, control ecs.Entity, readFiles func() ([]string, error), readImage func() ([]byte, error)) bool {
	if runtime.GOOS == "js" {
		return false // Browser File handles are available only inside the paste event.
	}
	world := s.model.fontResources
	for _, f := range s.focus {
		if !f.pasteImages && f.dropID == "" {
			continue
		}
		if target, ok := world.HTMLControl(s.model.surface, f.id); !ok || target != control {
			continue
		}
		field := world.Mut[engineui.TextField](control)
		if native, ok := world.Get[htmlui.Control](control); field == nil || !ok || native.ReadOnly || native.Disabled {
			return false
		}
		if f.dropID != "" {
			if c := &s.model.fileClipboard; c.text != "" {
				if text, ok := state.ClipboardText(); ok && text == c.text {
					event := s.commitInput(state, control, field, f.ref)
					event.Kind = "paste"
					s.attachProjectFiles(event, c.project, c.paths)
					return true
				}
			}
			files, err := readFiles()
			if err != nil {
				s.model.logOutput("Extension: "+s.owner, fmt.Sprintf("[ERROR] 读取剪贴板文件：%v", err))
			} else if len(files) != 0 {
				event := s.commitInput(state, control, field, f.ref)
				event.Kind = "paste"
				s.attachFiles(event, files, nil)
				return true
			}
		}
		if !f.pasteImages {
			return false
		}
		data, err := readImage()
		if err != nil {
			s.model.logOutput("Extension: "+s.owner, fmt.Sprintf("[ERROR] 读取剪贴板图片：%v", err))
			return false
		}
		if len(data) == 0 {
			return false
		}
		event := s.commitInput(state, control, field, f.ref)
		s.send(clipboardImageEvent(event, data), "")
		return true
	}
	return false
}

// Files can be dropped on an opted-in control or its declared container.
// Browser pastes use the focused control instead of pointer coordinates.
func (m *workspaceModel) extensionFileTarget(x, y float32, paste bool) (*pencodeExtensionSurface, peb.EditorEvent) {
	w := m.fontResources
	if w == nil || m.screen != pencodeWorkspace || m.settingsOpen || m.quickOpen || m.fileContext.dialog != "" ||
		m.closing.action != pencodeCloseNone || m.market != nil && m.market.open {
		return nil, peb.EditorEvent{}
	}
	ui := &m.actions.ui
	for _, s := range [...]*pencodeExtensionSurface{ui.overlay, ui.panel, ui.editor} {
		if s == nil || !s.live() || ui.overlay != nil && s != ui.overlay && ui.overlay.ui.Kind == peb.Dialog {
			continue
		}
		if !paste && !m.pointerInsideRefs(w, x, y, []string{s.rootID}) {
			continue
		}
		for _, f := range s.focus {
			if f.dropID == "" || !paste && !m.pointerInsideRefs(w, x, y, []string{f.dropID}) {
				continue
			}
			control, ok := w.HTMLControl(m.surface, f.id)
			if !ok || paste && w.FocusedControl() != control {
				continue
			}
			field := w.Ref[engineui.TextField](control)
			if native, ok := w.Get[htmlui.Control](control); field == nil || !ok || native.ReadOnly || native.Disabled {
				continue
			}
			kind := "drop"
			if paste {
				kind = "paste"
			}
			return s, peb.EditorEvent{Kind: kind, Ref: f.ref, Value: field.Value, Anchor: uint32(max(0, field.Anchor)), Focus: uint32(max(0, field.Caret))}
		}
	}
	return nil, peb.EditorEvent{}
}

type extensionUpload struct {
	surface   *pencodeExtensionSurface
	kind, ref string
}

func (s *pencodeExtensionSurface) attachProjectFiles(event peb.EditorEvent, project *pencodeProject, paths []string) {
	names := make([]string, len(paths))
	for i, relative := range paths {
		names[i] = editorFilePath(project.Path, relative)
	}
	s.sendFiles(event, names, "", nil)
}

func (s *pencodeExtensionSurface) attachFiles(event peb.EditorEvent, names []string, files []browserUpload) {
	if files == nil && s.model.session.LocalWindow() {
		s.sendFiles(event, names, "", nil)
		return
	}
	if s.project == nil {
		s.sendFiles(event, nil, "", fmt.Errorf("请先打开项目目录"))
		return
	}
	j := &fileIOJob{kind: fileAttachment, project: s.project, workspace: s.project.workspace.ID, imports: names, browserFiles: files,
		attachment: &extensionUpload{surface: s, kind: event.Kind, ref: event.Ref}}
	if err := s.model.submitFileIO(j); err != nil {
		s.sendFiles(event, nil, "", err)
		return
	}
	event.InputType = "upload"
	s.send(event, strconv.FormatUint(j.id, 10))
}

func (u *extensionUpload) finish(id uint64, names []string, err error) {
	u.surface.sendFiles(peb.EditorEvent{Kind: u.kind, Ref: u.ref}, names, strconv.FormatUint(id, 10), err)
}

func (s *pencodeExtensionSurface) sendFiles(event peb.EditorEvent, names []string, upload string, err error) {
	if err == nil {
		event.InputType, event.Data = "files", strings.Join(names, "\x00")
		if len(event.Data) > peb.MaxDocument || !utf8.ValidString(event.Data) {
			err = fmt.Errorf("文件路径过长或编码无效")
		}
	}
	if err != nil {
		event.InputType, event.Data = "error", err.Error()
	}
	s.send(event, upload)
}

func clipboardImageEvent(event peb.EditorEvent, data []byte) peb.EditorEvent {
	event.Kind, event.InputType = "paste", "image/png"
	if base64.StdEncoding.EncodedLen(len(data))+len("data:image/png;base64,") > peb.MaxDocument {
		event.InputType, event.Data = "error", "图片过大，请粘贴小于 1.5 MiB 的图片"
	} else {
		event.Data = "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	}
	return event
}
