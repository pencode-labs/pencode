package workbench

import (
	"strings"

	"github.com/pencode-labs/pencode/lsp"
)

// Keep named PHP blocks for reviews without server symbols. Use the same
// tokens as comment filtering so braces in strings and comments do not count.
type graphPHPBlocks struct {
	symbols []graphSymbol
	stack   []int // symbol index + 1, or zero for an unnamed block
	pending graphSymbol
}

func (d *graphDocument) phpDeclarations() {
	blocks := d.php
	d.php = nil
	if len(d.symbols) != 0 {
		return
	}
	// Reuse the declaration buffer in source order so methods override classes.
	d.symbols = blocks[:0]
	for _, s := range blocks {
		if s.Range.End.Line == 0 {
			s.Range.End.Line = len(d.owners)
		}
		if d.client != nil {
			at := &s.SelectionRange.Start
			row := d.file.rows[d.rowIndex[at.Line]]
			pos, _ := lsp.PositionAt(row.text, at.Character, d.client.Encoding)
			at.Character = pos.Character
		}
		d.declare(s)
	}
}

func (p *graphPHPBlocks) token(text, capture string, line, column int) {
	s := &p.pending
	switch text {
	case "{":
		id := 0
		if s.Name != "" {
			s.open = int32(line + 1)
			p.symbols = append(p.symbols, *s)
			id = len(p.symbols)
		}
		p.stack = append(p.stack, id)
		*s = graphSymbol{}
	case "}":
		if n := len(p.stack); n > 0 {
			if id := p.stack[n-1]; id != 0 {
				p.symbols[id-1].Range.End.Line = line + 1
			}
			p.stack = p.stack[:n-1]
		}
		*s = graphSymbol{}
	case ";":
		*s = graphSymbol{}
	case "&": // function &name()
	default:
		if s.Kind != 0 {
			if s.Name == "" {
				if capture == "function" || capture == "variable" {
					s.Name = text
					s.SelectionRange.Start = lsp.Position{Line: line, Character: column}
				} else {
					*s = graphSymbol{} // anonymous class or closure
				}
			}
			return
		}
		if capture == "keyword" {
			switch {
			case strings.EqualFold(text, "function"):
				s.Kind = 12
			case strings.EqualFold(text, "class"), strings.EqualFold(text, "trait"):
				s.Kind = 5
			case strings.EqualFold(text, "interface"):
				s.Kind = 11
			case strings.EqualFold(text, "enum"):
				s.Kind = 10
			}
			s.Range.Start.Line = line
		}
	}
}
