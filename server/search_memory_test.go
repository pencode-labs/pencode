package server

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/pencode-labs/pencode/protocol"
	"github.com/pencode-labs/pencode/textsearch"
)

func TestLiteralSearchBatchRejectsPartialAndBinaryFiles(t *testing.T) {
	var batch literalSearchBatch
	if !batch.read("first", strings.NewReader("一"), 1) {
		t.Fatal("valid growing file rejected")
	}
	for _, r := range []io.Reader{
		strings.NewReader("a\x00b"),
		strings.NewReader("bad\xff"),
		io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(io.ErrClosedPipe)),
		strings.NewReader(strings.Repeat("x", protocol.TextSearchFileLimit+1)),
	} {
		if batch.read("bad", r, 1) || string(batch.data) != "一\x00" || len(batch.docs) != 1 {
			t.Fatal("invalid file corrupted earlier records")
		}
	}
	if !batch.read("last", strings.NewReader("end"), 12) || string(batch.data) != "一\x00end\x00" ||
		len(batch.docs) != 2 || batch.docs[1] != (searchBuffer{"last", 4, 7}) {
		t.Fatal("incorrect document boundary after skipped files")
	}
}

func BenchmarkSearchTextFiles(b *testing.B) {
	root := b.TempDir()
	data := []byte(strings.Repeat("abc def ghi jkl\n", (64<<10)/16))
	copy(data, "needle")
	for i := range 100 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("%03d.txt", i)), data, 0600); err != nil {
			b.Fatal(err)
		}
	}
	for _, test := range []struct {
		name, query string
		flags       uint32
	}{
		{"literal", "missing", 1}, {"fold", "missing", 0}, {"regexp", "missing[0-9]+", 4},
		{"literalHits", "needle", 1}, {"regexpScan", "[a-z]{6,}", 5},
	} {
		b.Run(test.name, func(b *testing.B) {
			var request, result protocol.Encoder
			request.String(".")
			request.String(test.query)
			request.String("")
			request.U32(test.flags)
			request.U32(0)
			var s services
			b.ReportAllocs()
			for b.Loop() {
				result.Reset()
				d := protocol.Decoder{Buffer: request.Buffer}
				if err := s.searchText(context.Background(), root, &d, &result); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestRegexpSearchOrderedPreviews(t *testing.T) {
	p, err := textsearch.Compile("[0-9]+", textsearch.Options{Regex: true})
	if err != nil {
		t.Fatal(err)
	}
	var result searchResults
	err = result.searchRegexp(t.Context(), nil, p, func(visit func(searchCandidate) error) error {
		for i := range 12 {
			content := []byte(strings.Repeat(fmt.Sprintf("中%d\n", i), 750))
			if i == 1 {
				content[0] = 0
			}
			if err := visit(searchCandidate{path: fmt.Sprintf("%d", i), content: content, limit: result.remaining()}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || !result.Truncated || result.shown != protocol.TextSearchLimit || result.Skipped != 1 || len(result.Files) != 11 {
		t.Fatalf("files=%d shown=%d skipped=%d truncated=%t: %v", len(result.Files), result.shown, result.Skipped, result.Truncated, err)
	}
	for i, f := range result.Files {
		number := i
		if i > 0 {
			number++
		}
		want := min(750, max(0, protocol.TextSearchLimit-750*i))
		if f.Path != fmt.Sprint(number) || f.Count != 750 || len(f.Matches) != want {
			t.Fatalf("file %d: got %q, %d matches, %d previews", i, f.Path, f.Count, len(f.Matches))
		}
		if want != 0 && f.Matches[want-1].Preview != "中"+f.Path {
			t.Fatalf("file %d: incorrect preview", i)
		}
	}
}
