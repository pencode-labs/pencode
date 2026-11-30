//go:build !js

package workbench

import (
	_ "embed"
	"sync"

	"github.com/onix-engine/onix/font"
)

//go:embed fonts/SymbolsNerdFontMono-Regular.ttf
var pencodeSymbolData []byte

// Shared across workspace views and font selections; regular text still uses
// the selected system or extension face and its original line metrics.
var pencodeSymbols = sync.OnceValues(func() (*font.Face, error) {
	return font.Parse(pencodeSymbolData)
})
