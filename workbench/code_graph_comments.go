package workbench

import (
	"sort"
	"strings"

	"github.com/onix-engine/onix/syntax"
	"github.com/pencode-labs/pencode/lsp"
)

// Keep only comment spans from the editor grammar. Parsing the whole version
// preserves block comments and strings that start outside the diff.
type graphComment struct {
	line, start, end int
}

type graphComments []graphComment

func graphCommentSpans(doc *syntax.Document, name, text string, current *graphDocument) graphComments {
	spans := graphComments{}
	if text == "" || doc.Update(name, text) != nil {
		return spans
	}
	tokens := doc.CaptureSet()
	php := current != nil && doc.Language() == "php"
	var blocks graphPHPBlocks
	line, start, prev := 0, 0, 0
	for _, r := range tokens.Ranges {
		capture := tokens.Kinds[r.Kind].Capture
		if capture != "comment" && (!php || capture == "text" || capture == "string") {
			continue
		}
		gap := text[prev:r.Start]
		if n := strings.Count(gap, "\n"); n != 0 {
			line += n
			start = prev + strings.LastIndexByte(gap, '\n') + 1
		}
		prev = int(r.End)
		if capture != "comment" {
			blocks.token(text[r.Start:r.End], capture, line, int(r.Start)-start)
			continue
		}
		spans = append(spans, graphComment{line, int(r.Start) - start, prev - start})
	}
	if php {
		current.php = blocks.symbols
	}
	return spans
}

func (c graphComments) at(line int) graphComments {
	i := sort.Search(len(c), func(i int) bool { return c[i].line >= line })
	end := i
	for end < len(c) && c[end].line == line {
		end++
	}
	return c[i:end]
}

// Most comments either occupy the entire line or follow the last token.
// Only a comment embedded between code fragments needs a joined string.
func (c graphComments) code(text string) string {
	var code strings.Builder
	start := 0
	for _, span := range c {
		if span.start > start {
			if span.end >= len(text) && start == 0 {
				return strings.TrimRight(text[:span.start], " \t")
			}
			code.WriteString(text[start:span.start])
		}
		start = min(span.end, len(text))
	}
	if code.Len() == 0 {
		return strings.TrimRight(text[start:], " \t")
	}
	code.WriteString(text[start:])
	return strings.TrimRight(code.String(), " \t")
}

// Match the non-comment portions of replacements, skipping standalone
// comments on either side. Preserve indentation, which can affect semantics.
func (d *graphDocument) classifyEdits(removed, added []graphLine, before graphComments) {
	if len(before)+len(d.comments) == 0 {
		d.deferSymbols = false
		return
	}
	next := func(rows *[]graphLine, comments graphComments) (*graphLine, string, bool) {
		for len(*rows) != 0 {
			row := &(*rows)[0]
			*rows = (*rows)[1:]
			spans := comments.at(row.number - 1)
			code := spans.code(row.text)
			if code != "" {
				return row, code, len(spans) != 0
			}
			row.commentOnly = true
		}
		return nil, "", false
	}
	for len(removed)+len(added) != 0 {
		old, left, hadComment := next(&removed, before)
		current, right, hasComment := next(&added, d.comments)
		if old != nil && current != nil && (hadComment || hasComment) && left == right {
			old.commentOnly, current.commentOnly = true, true
		} else if old != nil || current != nil {
			d.deferSymbols = false
		}
	}
}

// Language servers may include documentation links in references.
func (d *graphDocument) inComment(at lsp.Position) bool {
	if d.comments == nil {
		d.comments = graphCommentSpans(new(syntax.Document), d.file.path, d.file.current, nil)
	}
	spans := d.comments.at(at.Line)
	if len(spans) == 0 || at.Line < 0 || at.Line >= len(d.rowIndex) {
		return false
	}
	offset := d.lineOffset(d.rowIndex[at.Line], at.Character)
	for _, span := range spans {
		if offset >= span.start && offset < span.end {
			return true
		}
	}
	return false
}
