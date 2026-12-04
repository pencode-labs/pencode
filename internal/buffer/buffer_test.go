package buffer

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReadAllSizeHintsAndLimits(t *testing.T) {
	b := Get(0)
	defer Put(b)
	for _, test := range []struct {
		err   error
		text  string
		size  int
		limit int
	}{
		{text: "", size: 0, limit: 0, err: nil},
		{text: "short", size: 20, limit: 32, err: nil},
		{text: strings.Repeat("a", 4096), size: 1, limit: 4096, err: nil},
		{text: strings.Repeat("b", 4097), size: 4096, limit: 4096, err: ErrLimit},
		{text: "next", size: 0, limit: 10, err: nil},
	} {
		err := b.ReadAll(strings.NewReader(test.text), test.size, test.limit)
		if !errors.Is(err, test.err) || string(b.Bytes) != test.text {
			t.Fatalf("hint=%d limit=%d: bytes=%d error=%v", test.size, test.limit, len(b.Bytes), err)
		}
		frame, err := AppendReadAll([]byte("header"), strings.NewReader(test.text), test.size, test.limit)
		if !errors.Is(err, test.err) || string(frame) != "header"+test.text {
			t.Fatalf("appended read changed prefix, contents or byte limit: size=%d err=%v", test.size, err)
		}
	}
	failure := errors.New("read failed")
	if err := b.ReadAll(io.MultiReader(strings.NewReader("partial"), failingReader{failure}), 20, 32); !errors.Is(err, failure) || string(b.Bytes) != "partial" {
		t.Fatal(string(b.Bytes), err)
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestWarmBufferReuse(t *testing.T) {
	for _, size := range sizes {
		b := Get(size)
		copy(b.Bytes, "kept")
		b.Resize(size / 2)
		b.Resize(size)
		if string(b.Bytes[:4]) != "kept" {
			t.Fatal("resize lost data")
		}
		Put(b)
		for range 100 {
			b := Get(size)
			if len(b.Bytes) != size || cap(b.Bytes) > size {
				t.Fatalf("unexpected buffer size %d/%d for %d", len(b.Bytes), cap(b.Bytes), size)
			}
			b.Bytes[0] = 1
			Put(b)
		}
	}
	b := Get(4096)
	defer Put(b)
	data := bytes.Repeat([]byte("x"), 2048)
	r := bytes.NewReader(data)
	if n := testing.AllocsPerRun(100, func() {
		r.Reset(data)
		if err := b.ReadAll(r, len(data), len(data)); err != nil {
			panic(err)
		}
	}); n != 0 {
		t.Fatalf("warm file read allocated %g times", n)
	}
}

func BenchmarkBufferReuse(b *testing.B) {
	Put(Get(32 << 10))
	for b.Loop() {
		value := Get(32 << 10)
		Put(value)
	}
}
