// Package buffer reuses exclusively owned temporary byte storage.
package buffer

import (
	"errors"
	"io"
	"slices"
	"sync"
	"weak"
)

var sizes = [...]int{1 << 10, 2 << 10, 4 << 10, 8 << 10, 16 << 10, 32 << 10, 64 << 10, 128 << 10, 256 << 10, 512 << 10, 1 << 20}
var pools [len(sizes)]sync.Pool

var ErrLimit = errors.New("buffer: read exceeds limit")

// Buffer must not be accessed after Put or shared while being resized.
type Buffer struct{ Bytes []byte }

// Scratch belongs to one reader. Small buffers stay warm, while a GC can
// reclaim storage from an occasional large message once its caller lets go.
type Scratch struct {
	large weak.Pointer[[]byte]
	small []byte
}

// AtLeast returns reusable storage with at least size bytes. Its contents
// are borrowed until the next call.
func (s *Scratch) AtLeast(size int) []byte {
	if size <= 64<<10 {
		if len(s.small) < size {
			s.small = make([]byte, size)
		}
		return s.small
	}
	if cached := s.large.Value(); cached != nil && len(*cached) >= size {
		return *cached
	}
	data := make([]byte, size)
	s.large = weak.Make(&data)
	return data
}

func Get(size int) *Buffer {
	for i, capacity := range sizes {
		if size <= capacity {
			if value := pools[i].Get(); value != nil {
				b := value.(*Buffer)
				b.Resize(size)
				return b
			}
			return &Buffer{Bytes: make([]byte, size, capacity)}
		}
	}
	return &Buffer{Bytes: make([]byte, size)}
}

func Put(b *Buffer) {
	if b == nil {
		return
	}
	for i, capacity := range sizes {
		if cap(b.Bytes) <= capacity {
			b.Bytes = b.Bytes[:0]
			pools[i].Put(b)
			return
		}
	}
}

func (b *Buffer) Resize(size int) {
	if size > cap(b.Bytes) {
		for _, tier := range sizes {
			if size <= tier {
				next := make([]byte, size, tier)
				copy(next, b.Bytes)
				b.Bytes = next
				return
			}
		}
		b.Bytes = slices.Grow(b.Bytes, size-len(b.Bytes))
	}
	b.Bytes = b.Bytes[:size]
}

// ReadAll uses a size hint, detects files growing beyond limit, and retains its
// storage for the next file. A successful read owns exactly the bytes returned.
func (b *Buffer) ReadAll(r io.Reader, size, limit int) error {
	var err error
	b.Bytes, err = AppendReadAll(b.Bytes[:0], r, size, limit)
	return err
}

// AppendReadAll preserves dst's prefix and reads at most limit+1 additional bytes.
func AppendReadAll(dst []byte, r io.Reader, size, limit int) ([]byte, error) {
	start := len(dst)
	want := min(size, limit) + 1
	for {
		dst = slices.Grow(dst, want)
		n, err := io.ReadFull(r, dst[len(dst):len(dst)+want])
		dst = dst[:len(dst)+n]
		used := len(dst) - start
		if used > limit {
			return dst, ErrLimit
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return dst, nil
		}
		if err != nil {
			return dst, err
		}
		want = min(limit+1-used, max(512, used))
	}
}
