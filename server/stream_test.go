package server

import (
	"context"
	"io"
	"testing"
	"time"
	"weak"

	"github.com/pencode-labs/pencode/protocol"
)

func TestStreamWindowAndWarmReadAllocations(t *testing.T) {
	const count = protocol.StreamWindow / protocol.ChunkSize
	s := &serviceStream{ready: make(chan serviceChunk, count), available: make(chan weak.Pointer[streamBuffer], count), done: make(chan struct{})}
	for range count {
		s.available <- weak.Pointer[streamBuffer]{}
	}
	queue := func(n int, first byte, err error) {
		chunk := acquireChunk(<-s.available)
		chunk.n, chunk.data[0], chunk.err = n, first, err
		s.ready <- chunk
	}
	e := protocol.Encoder{Buffer: make([]byte, 0, protocol.StreamWindow+8)}
	run := func() {
		e.Reset()
		for i := range count {
			queue(protocol.ChunkSize, byte(i), nil)
		}
		if err := s.read(context.Background(), &serviceReply{result: &e}); err != nil {
			panic(err)
		}
		d := protocol.Decoder{Buffer: e.Buffer}
		ended, data := d.U32(), d.Bytes()
		if ended != 0 || len(data) != protocol.StreamWindow || d.Done() != nil {
			panic("stream window corrupted")
		}
		for i := range count {
			if data[i*protocol.ChunkSize] != byte(i) {
				panic("stream chunks reordered")
			}
		}
	}
	run()
	if allocations := testing.AllocsPerRun(100, run); allocations != 0 {
		t.Fatalf("warm batched stream read allocated %g times", allocations)
	}
	// A single byte must be returned without waiting to fill the window.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	queue(1, 'x', nil)
	e.Reset()
	if err := s.read(ctx, &serviceReply{result: &e}); err != nil {
		t.Fatal("interactive read waited for more data", err)
	}
	d := protocol.Decoder{Buffer: e.Buffer}
	if d.U32() != 0 || string(d.Bytes()) != "x" || d.Done() != nil {
		t.Fatal("lost interactive output")
	}
	// EOF may accompany the final bytes, including a partial UTF-8 sequence.
	queue(1, 0xf0, io.EOF)
	e.Reset()
	if err := s.read(ctx, &serviceReply{result: &e}); err != nil {
		t.Fatal(err)
	}
	d = protocol.Decoder{Buffer: e.Buffer}
	if d.U32() != 1 || len(d.Bytes()) != 1 || d.Done() != nil {
		t.Fatal("lost final stream bytes")
	}
}
