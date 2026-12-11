package textsearch

import (
	"bytes"
	"strings"
	"unicode"
)

// FileSuffixFilter keeps the editable text and the suffixes shared by a search job.
type FileSuffixFilter struct {
	text     string
	suffixes []string
}

func ParseFileSuffixFilter(text string) FileSuffixFilter {
	filter := FileSuffixFilter{text: text}
	for suffix := range strings.FieldsFuncSeq(text, func(r rune) bool {
		return r == ',' || r == '，' || unicode.IsSpace(r)
	}) {
		if bare, ok := strings.CutPrefix(suffix, "*."); ok {
			suffix = bare
		} else {
			suffix = strings.TrimPrefix(suffix, ".")
		}
		filter.suffixes = append(filter.suffixes, suffix)
	}
	return filter
}

func (f FileSuffixFilter) String() string { return f.text }
func (f FileSuffixFilter) Empty() bool    { return len(f.suffixes) == 0 }

func (f FileSuffixFilter) Matches[T string | []byte](name T) bool {
	if f.Empty() {
		return true
	}
	for i := len(name) - 1; i >= 0 && name[i] != '/'; i-- {
		if name[i] == '.' {
			for _, suffix := range f.suffixes {
				if bytes.EqualFold([]byte(name[i+1:]), []byte(suffix)) {
					return true
				}
			}
		}
	}
	return false
}
