package client

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pencode-labs/pencode/protocol"
)

type countedIndexConn struct {
	net.Conn
	written atomic.Int64
}

func (c *countedIndexConn) Write(p []byte) (int, error) {
	c.written.Add(int64(len(p)))
	return c.Conn.Write(p)
}

func TestIndexDeltaTransfersOnlyChangedPaths(t *testing.T) {
	var conn *countedIndexConn
	c, w := peer(t, func(n net.Conn) io.ReadWriteCloser {
		conn = &countedIndexConn{Conn: n}
		return conn
	})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir := filepath.Join(w.Path, "src")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 2048 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("source-%04d.go", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	watch := c.WatchFiles(w.Path)
	if _, err := watch.Next(ctx, nil); err != nil {
		t.Fatal(err)
	}
	settleWorkspaceWatch(t, watch)
	read := func(id uint64) []protocol.IndexEntry {
		t.Helper()
		var all, page []protocol.IndexEntry
		for {
			var done bool
			var message string
			var err error
			page, done, message, err = c.IndexPage(ctx, id, len(all), page[:0])
			if err != nil || message != "" {
				t.Fatal(err, message)
			}
			all = append(all, page...)
			if done {
				return all
			}
		}
	}
	base, err := c.OpenIndex(ctx, w.Path)
	if err != nil {
		t.Fatal(err)
	}
	rows := read(base)
	if err := os.Rename(filepath.Join(dir, "source-0000.go"), filepath.Join(dir, "z.go")); err != nil {
		t.Fatal(err)
	}
	if _, err := watch.Next(ctx, nil); err != nil {
		t.Fatal(err)
	}
	id, err := c.RefreshIndex(ctx, w.Path, base)
	if err != nil {
		t.Fatal(err)
	}
	before := conn.written.Load()
	edits, added, err := c.IndexDelta(ctx, id, base, len(rows))
	deltaBytes := conn.written.Load() - before
	if err != nil || len(edits) != 2 || len(added) != 1 || added[0].Path != "src/z.go" {
		t.Fatalf("edits=%v, added=%v, err=%v", edits, added, err)
	}
	before = conn.written.Load()
	want := read(id)
	fullBytes := conn.written.Load() - before
	t.Logf("%d existing rows, %d inserted path, %d delta reply bytes, %d full-page reply bytes", len(rows), len(added), deltaBytes, fullBytes)
	if deltaBytes >= 256 || fullBytes < 32*1024 {
		t.Fatal("wire size no longer scales with the edit")
	}
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		start := len(added) - e.Inserted
		rows = slices.Replace(rows, e.Start, e.Start+e.Removed, added[start:]...)
		added = added[:start]
	}
	if !slices.Equal(rows, want) {
		t.Fatal("patched tree differs from the full snapshot")
	}
	if e, _, err := c.IndexDelta(ctx, id, base, len(rows)-1); err != nil || e != nil {
		t.Fatalf("wrong baseline length accepted: %v %v", e, err)
	}
	clean, err := c.RefreshIndex(ctx, w.Path, id)
	if err != nil {
		t.Fatal(err)
	}
	if e, a, err := c.IndexDelta(ctx, clean, id, len(rows)); err != nil || e == nil || len(e)+len(a) != 0 {
		t.Fatalf("clean delta = %v %v %v", e, a, err)
	}
	// Manual refresh checks disk even when the watch reports a clean tree.
	verified, err := c.RescanIndex(ctx, w.Path, clean)
	if err != nil {
		t.Fatal(err)
	}
	if e, _, err := c.IndexDelta(ctx, verified, clean, len(rows)); err != nil || e != nil {
		t.Fatalf("manual refresh reused watcher hints: %v %v", e, err)
	}
	if paths, err := c.SearchPaths(ctx, clean, "src/z.go", false, nil); err != nil || !slices.Equal(paths, []string{"src/z.go"}) {
		t.Fatalf("manual refresh lost the visible search index: %v %v", paths, err)
	}
	// Removing through the file service can refresh before the native event is delivered.
	if err := c.Remove(ctx, w.ID, "src/z.go"); err != nil {
		t.Fatal(err)
	}
	deleted, err := c.RefreshIndex(ctx, w.Path, verified)
	if err != nil {
		t.Fatal(err)
	}
	before = conn.written.Load()
	edits, added, err = c.IndexDelta(ctx, deleted, verified, len(rows))
	deleteBytes := conn.written.Load() - before
	if err != nil || !slices.Equal(edits, []protocol.IndexEdit{{Start: len(rows) - 1, Removed: 1}}) || len(added) != 0 || deleteBytes >= 256 {
		t.Fatalf("delete delta: %v, added %v, %d bytes, %v", edits, added, deleteBytes, err)
	}
	t.Logf("deleting one file from %d rows used %d delta reply bytes", len(rows), deleteBytes)
	rows = rows[:len(rows)-1]
	clean = deleted
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.go\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for {
		event, err := watch.Next(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if event.Changes&protocol.WorkspaceIgnoreChanged != 0 {
			break
		}
	}
	next, err := c.RefreshIndex(ctx, w.Path, clean)
	if err != nil {
		t.Fatal(err)
	}
	if e, _, err := c.IndexDelta(ctx, next, clean, len(rows)); err != nil || e != nil {
		t.Fatalf("ignore rule edit reused old decorations: %v %v", e, err)
	}
}

func TestIndexDeltaRejectsInvalidEdits(t *testing.T) {
	for _, fields := range [][]uint32{
		{1, 1, 2, 1, 0}, {1, 1, 0, 0, 257}, {1, 2, 1, 1, 0, 0, 1, 0},
		{1, 1, 0, 0, 0}, {1, 1, 0, 0, 1}, {0, 1}, {2, 0},
	} {
		var e protocol.Encoder
		for _, v := range fields {
			e.U32(v)
		}
		if _, _, err := decodeIndexDelta(&protocol.Decoder{Buffer: e.Buffer}, 2); err == nil {
			t.Fatalf("invalid index edit accepted: %v", fields)
		}
	}
}
