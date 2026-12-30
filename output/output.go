// Package output retains bounded, named output streams shared by the workbench
// and extension workers. Idle reads and writes after warm-up do not allocate.
package output

import (
	"context"
	"math/bits"
	"sync"
	"time"
	"unicode/utf8"
)

const Capacity = 64 * 1024

type Store struct {
	byName   map[string]*Channel
	wake     func()
	channels []*Channel
	revision uint64
	mu       sync.Mutex
}

type Channel struct {
	store                    *Store
	Name                     string
	text                     string
	data                     []byte
	stamps                   []stamp
	start, used, firstStamp  int
	written                  uint64
	revision, cachedRevision uint64
}

func (s *Store) SetWake(wake func()) {
	s.mu.Lock()
	s.wake = wake
	s.mu.Unlock()
}

func (s *Store) Channel(name string) *Channel {
	s.mu.Lock()
	if c := s.byName[name]; c != nil {
		s.mu.Unlock()
		return c
	}
	if s.byName == nil {
		s.byName = make(map[string]*Channel)
	}
	c := &Channel{store: s, Name: name}
	s.byName[name] = c
	s.channels = append(s.channels, c)
	s.revision++
	wake := s.wake
	s.mu.Unlock()
	if wake != nil {
		wake()
	}
	return c
}

func (s *Store) Revision() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision
}

// Channels reuses the caller's slice; channels have stable identity and order.
func (s *Store) Channels(dst []*Channel) []*Channel {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append(dst[:0], s.channels...)
}

func (c *Channel) Write(p []byte) (int, error) {
	n := len(p)
	if n == 0 {
		return 0, nil
	}
	s := c.store
	s.mu.Lock()
	c.recordWrite(n, time.Now().UnixMilli())
	if len(p) >= Capacity {
		p = p[len(p)-Capacity:]
		c.start, c.used = 0, 0
	}
	// Only a full-size ring can wrap, so growth always copies a linear prefix.
	if need := min(c.used+len(p), Capacity); need > len(c.data) {
		data := make([]byte, max(1024, 1<<bits.Len(uint(need-1))))
		copy(data, c.data[:c.used])
		c.data = data
	}
	end := (c.start + c.used) % Capacity
	first := copy(c.data[end:], p)
	copy(c.data, p[first:])
	overflow := max(0, c.used+len(p)-Capacity)
	c.start = (c.start + overflow) % Capacity
	c.used = min(Capacity, c.used+len(p))
	c.revision++
	s.revision++
	wake := s.wake
	s.mu.Unlock()
	if wake != nil {
		wake()
	}
	return n, nil
}

func (c *Channel) Clear() {
	s := c.store
	s.mu.Lock()
	c.start, c.used = 0, 0
	c.stamps = c.stamps[:0]
	c.firstStamp = 0
	c.text = ""
	c.revision++
	s.revision++
	wake := s.wake
	s.mu.Unlock()
	if wake != nil {
		wake()
	}
}

func (c *Channel) Snapshot() (string, uint64) {
	s := c.store
	s.mu.Lock()
	defer s.mu.Unlock()
	return c.snapshotLocked(), c.revision
}

func (c *Channel) snapshotLocked() string {
	if c.cachedRevision != c.revision {
		first := min(c.used, Capacity-c.start)
		c.text = string(c.data[c.start:c.start+first]) + string(c.data[:c.used-first])
		// A ring wrap may drop the start of a UTF-8 character.
		for len(c.text) > 0 && !utf8.RuneStart(c.text[0]) {
			c.text = c.text[1:]
		}
		c.cachedRevision = c.revision
	}
	return c.text
}

type storeKey struct{}

func WithStore(ctx context.Context, store *Store) context.Context {
	return context.WithValue(ctx, storeKey{}, store)
}

func FromContext(ctx context.Context) *Store {
	s, _ := ctx.Value(storeKey{}).(*Store)
	return s
}
