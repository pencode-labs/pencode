package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pencode-labs/pencode/protocol"
)

func TestUploadPublishesOnlyCompleteFiles(t *testing.T) {
	s, p, _ := importFixture(t)
	send := func(flags uint32, data string) error {
		t.Helper()
		var e protocol.Encoder
		e.U64(p.ID)
		e.U64(1)
		e.U32(flags)
		if flags&protocol.UploadBegin != 0 {
			e.String("image.png")
			e.String("")
			e.U32(0644)
			e.U64(4)
		}
		return s.Upload(&protocol.Decoder{Buffer: append(e.Buffer, data...)}, &protocol.Encoder{})
	}
	if err := send(protocol.UploadBegin, "da"); err != nil {
		t.Fatal(err)
	}
	write(t, p, "image.png", "concurrent")
	assertCode(t, send(protocol.UploadFinal, "ta"), protocol.Conflict)
	if err := send(protocol.UploadBegin|protocol.UploadOverwrite|protocol.UploadFinal, "da"); err == nil {
		t.Fatal("published truncated upload")
	}
	if err := send(protocol.UploadBegin|protocol.UploadOverwrite, "da"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if got, err := os.ReadFile(filepath.Join(p.Path, "image.png")); err != nil || string(got) != "concurrent" {
		t.Fatalf("changed file: %q, %v", got, err)
	}
	if entries, err := os.ReadDir(p.Path); err != nil || len(entries) != 1 {
		t.Fatalf("staging files survived disconnect: %v, %v", entries, err)
	}
}
