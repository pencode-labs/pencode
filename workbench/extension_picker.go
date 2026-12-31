//go:build !js

package workbench

import (
	"github.com/onix-engine/onix/window"
	"github.com/pencode-labs/pencode/peb"
)

func (s *pencodeExtensionSurface) pickFiles(event peb.EditorEvent) {
	m := s.model
	options := window.FileDialogOptions{Title: m.tr("选择文件")}
	if m.session.LocalWindow() && s.project != nil {
		options.DefaultPath = s.project.Path
	}
	names, err := m.app.OpenFiles(options)
	if err != nil {
		s.sendFiles(event, nil, "", err)
	} else if len(names) != 0 {
		s.attachFiles(event, names, nil)
	}
}
