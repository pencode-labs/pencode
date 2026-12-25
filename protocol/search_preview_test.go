package protocol

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/pencode-labs/pencode/textsearch"
)

func BenchmarkSearchFilePreviews(b *testing.B) {
	for _, tc := range []struct {
		name, unit string
		n          int
	}{
		{"UnicodeLong", strings.Repeat("编", 2048) + "x", 128},
		{"AsciiLong", strings.Repeat("a", 6144) + "x", 128},
		{"Short", "short 行 x\r\n", 1000},
		{"Sparse", strings.Repeat("short 行 _\r\n", 4999) + "short 行 x\r\n", 10},
	} {
		b.Run(tc.name, func(b *testing.B) {
			content := []byte(strings.Repeat(tc.unit, tc.n))
			matches := make([]textsearch.Match, tc.n)
			pos := strings.IndexByte(tc.unit, 'x')
			for i := range matches {
				at := i*len(tc.unit) + pos
				matches[i] = textsearch.Match{Start: at, End: at + 1}
			}
			var file SearchFile
			file.SetPreviews(content, matches)
			b.ReportAllocs()
			for b.Loop() {
				file.SetPreviews(content, matches)
			}
		})
	}
}

func TestSearchFilePreviewOffsets(t *testing.T) {
	for _, s := range []string{"", "abc\r\nx\n", strings.Repeat("one\r\n二\n", 100), "你好🙂\r\n一二\n三🍃\n", strings.Repeat("汉字abc🙂", 190) + "\r\n" + strings.Repeat("世界", 240)} {
		var offsets []textsearch.Match
		for i, r := range s {
			offsets = append(offsets, textsearch.Match{Start: i, End: i + utf8.RuneLen(r)})
		}
		offsets = append(offsets, textsearch.Match{Start: len(s), End: len(s)})
		for _, stride := range []int{1, 97} {
			var displayed []textsearch.Match
			for i := 0; i < len(offsets); i += stride {
				displayed = append(displayed, offsets[i])
			}
			var f SearchFile
			f.SetPreviews([]byte(s), displayed)
			if len(displayed) != len(f.Matches) {
				t.Fatalf("got %d previews, want %d", len(f.Matches), len(displayed))
			}
			for i, m := range f.Matches {
				at := displayed[i].Start
				ls := strings.LastIndexByte(s[:at], '\n') + 1
				start := max(ls, at-80)
				for start > ls && !utf8.RuneStart(s[start]) {
					start--
				}
				end := len(s)
				if k := strings.IndexByte(s[at:], '\n'); k >= 0 {
					end = k + at
				}
				end = min(end, start+320)
				for end < len(s) && !utf8.RuneStart(s[end]) {
					end--
				}
				want := TextMatch{
					Start: at, End: displayed[i].End,
					Line: strings.Count(s[:at], "\n") + 1, Column: utf8.RuneCountInString(s[ls:at]) + 1,
					PreviewStart: start, Preview: strings.TrimSuffix(s[start:end], "\r"),
				}
				if m != want {
					t.Fatalf("offset %d got %+v want %+v", at, m, want)
				}
			}
		}
	}
}
