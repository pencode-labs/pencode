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

// SetPreviews builds line locations and excerpts for ordered byte ranges.
func (file *SearchFile) SetPreviews(content []byte, displayed []textsearch.Match) {
	file.Matches = file.Matches[:0]
	line, offset, lineStart := 1, 0, 0
	for _, match := range displayed {
		for offset < match.Start {
			if content[offset] == '\n' {
				line++
				lineStart = offset + 1
			}
			offset++
		}
		end := bytes.IndexByte(content[match.Start:], '\n')
		if end < 0 {
			end = len(content)
		} else {
			end += match.Start
		}
		start := max(lineStart, match.Start-80)
		for start > lineStart && !utf8.RuneStart(content[start]) {
			start--
		}
		end = min(end, start+320)
		for end < len(content) && !utf8.RuneStart(content[end]) {
			end--
		}
		file.Matches = append(file.Matches, TextMatch{Start: match.Start, End: match.End, Line: line, Column: utf8.RuneCount(content[lineStart:match.Start]) + 1, PreviewStart: start, Preview: string(bytes.TrimSuffix(content[start:end], []byte("\r")))})
	}
}
