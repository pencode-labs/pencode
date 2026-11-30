package workbench

import (
	"errors"
	"fmt"
	"syscall/js"

	"github.com/onix-engine/onix/font"
	"github.com/onix-engine/onix/text"
)

func pencodeSymbols() (*font.Face, error) { return nil, nil }

func (s *Session) LoadBrowserFont() error {
	bytes := js.Global().Get("pencodeBrowserFont")
	if bytes.IsUndefined() {
		return errors.New("the bundled browser font is required to start Pencode")
	}
	js.Global().Delete("pencodeBrowserFont")
	data := make([]byte, bytes.Length())
	js.CopyBytesToGo(data, bytes)
	face, err := font.Parse(data)
	if err != nil {
		return fmt.Errorf("parse the bundled browser font: %w", err)
	}
	const family = "Noto Sans Mono CJK SC"
	s.fonts[family] = pencodeFont{label: family, regular: text.NewFont(face), source: font.SystemFont{Monospace: true}}
	return nil
}
