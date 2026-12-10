package workbench

import (
	"slices"
	"sync"

	uinode "github.com/onix-engine/onix/scene/node"
)

// Only validation and region lookup storage is pooled; published DOM trees and
// view strings keep their original ownership.
type pencodeExtensionScratch struct {
	previous     map[string]*pencodeExtensionRegion
	trees        map[string]*uinode.Node
	terminalText map[string]string
	refs         map[string]bool
	ids          map[string]bool
	regions      []pencodeExtensionRegion
}

var pencodeExtensionScratches = sync.Pool{New: func() any {
	return &pencodeExtensionScratch{
		previous:     make(map[string]*pencodeExtensionRegion),
		trees:        make(map[string]*uinode.Node),
		terminalText: make(map[string]string),
		refs:         make(map[string]bool),
		ids:          make(map[string]bool),
	}
}}

func (s *pencodeExtensionScratch) release() {
	if max(len(s.previous), len(s.trees), len(s.refs), len(s.ids), len(s.terminalText), cap(s.regions)) > 4096 {
		return
	}
	clear(s.previous)
	clear(s.trees)
	clear(s.terminalText)
	clear(s.refs)
	clear(s.ids)
	clear(s.regions)
	s.regions = s.regions[:0]
	pencodeExtensionScratches.Put(s)
}

func (s *pencodeExtensionScratch) resizeRegions(size int) []pencodeExtensionRegion {
	s.regions = slices.Grow(s.regions[:0], size)[:size]
	return s.regions
}
