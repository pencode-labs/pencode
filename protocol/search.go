package protocol

import (
	"bytes"
	"unicode/utf8"

	"github.com/pencode-labs/pencode/textsearch"
)

const TextSearchLimit = 2000
const TextSearchFileLimit = 2 << 20
const TextSearchFilesLimit = 65536

type SearchDocument struct{ Path, Content string }
type TextMatch struct {
	Preview                  string
	Start, End, Line, Column int
	PreviewStart             int
}
type SearchFile struct {
	Path, Digest string
	Matches      []TextMatch
	Count        int
}
type SearchResult struct {
	Files     []SearchFile
	Truncated bool
	Skipped   int
}

func SearchFlags(options textsearch.Options) uint32 {
	var flags uint32
	if options.CaseSensitive {
		flags |= 1
	}
	if options.WholeWord {
		flags |= 2
	}
	if options.Regex {
		flags |= 4
	}
	if options.PreserveCase {
		flags |= 8
	}
	return flags
}
func SearchOptions(flags uint32) textsearch.Options {
	return textsearch.Options{CaseSensitive: flags&1 != 0, WholeWord: flags&2 != 0, Regex: flags&4 != 0, PreserveCase: flags&8 != 0}
}

// SetPreviews builds locations and excerpts for ordered matches in UTF-8 text.
func (file *SearchFile) SetPreviews(content []byte, displayed []textsearch.Match) {
	if cap(file.Matches) < len(displayed) {
		file.Matches = make([]TextMatch, len(displayed))
	} else {
		if len(displayed) < len(file.Matches) {
			clear(file.Matches[len(displayed):])
		}
		file.Matches = file.Matches[:len(displayed)]
	}
	line, column, offset, lineStart := 1, 1, 0, 0
	for i, match := range displayed {
		// Skip complete lines in bulk. Earlier matches on this line have
		// already accounted for every rune before offset.
		gap := content[offset:match.Start]
		if n := bytes.Count(gap, []byte{'\n'}); n != 0 {
			line += n
			lineStart = offset + bytes.LastIndexByte(gap, '\n') + 1
			column, offset = 1, lineStart
		}
		for _, b := range content[offset:match.Start] {
			if utf8.RuneStart(b) {
				column++
			}
		}
		offset = match.Start
		start := max(lineStart, match.Start-80)
		for start > lineStart && !utf8.RuneStart(content[start]) {
			start--
		}
		end := min(len(content), start+320)
		if n := bytes.IndexByte(content[match.Start:end], '\n'); n >= 0 {
			end = match.Start + n
		}
		for end < len(content) && !utf8.RuneStart(content[end]) {
			end--
		}
		file.Matches[i] = TextMatch{Start: match.Start, End: match.End, Line: line, Column: column, PreviewStart: start, Preview: string(bytes.TrimSuffix(content[start:end], []byte("\r")))}
	}
}
