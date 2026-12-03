package client

import (
	"context"
	"slices"
	"time"

	"github.com/onix-engine/onix/syntax"
	"github.com/onix-engine/onix/text/piecetree"
	"github.com/pencode-labs/pencode/protocol"
)

// Syntax owns a server lexical session. Updates transmit only the changed range.
// Like syntax.Document it belongs to one worker, never the render thread.
type Syntax struct {
	context     context.Context
	client      *Client
	path        string
	source      piecetree.Snapshot
	language    string
	painter     syntax.Painter
	captures    []syntax.TokenRange
	names       []syntax.Token
	tokens      []syntax.Token
	id, version uint64
	initialized bool
}

func (c *Client) NewSyntax(ctx context.Context) *Syntax {
	if c == nil {
		return &Syntax{context: ctx}
	}
	c.mu.Lock()
	c.next++
	id := c.next
	c.mu.Unlock()
	return &Syntax{client: c, id: id, context: ctx}
}
func (s *Syntax) Update[V piecetree.Value](path string, value V) error {
	source := piecetree.Text(value)
	if s.initialized && s.path == path && s.source == source {
		return nil
	}
	ctx, cancel := context.WithTimeout(s.context, 30*time.Second)
	defer cancel()
	start, end, next := s.source.ChangedRange(source)
	e := service(protocol.SyntaxAnalyze, "")
	e.U64(s.id)
	e.U64(s.version)
	e.String(path)
	e.U32(uint32(start))
	e.U32(uint32(end))
	e.String(source.Slice(start, next))
	d, err := s.client.execute(ctx, &e)
	if err != nil {
		s.Close()
		return err
	}
	version, language := d.U64(), d.String()
	if err := s.applyCaptureDelta(&d, source); err != nil {
		s.Close()
		return err
	}
	s.version, s.source, s.language = version, source, language
	s.path, s.initialized = path, true
	return nil
}
func (s *Syntax) UpdateSnapshot(path string, source piecetree.Snapshot) error {
	return s.Update(path, source)
}

func (s *Syntax) Tokens(theme *syntax.Theme, definitions *syntax.Definitions) []syntax.Token {
	s.tokens = s.PaintedTokens(theme, definitions).AppendTo(s.tokens[:0])
	return s.tokens
}

func (s *Syntax) PaintedTokens(theme *syntax.Theme, definitions *syntax.Definitions) syntax.TokenSet {
	return syntax.TokenSet{Ranges: s.captures, Kinds: s.painter.Tokens(s.language, s.names, theme, definitions)}
}
func (s *Syntax) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	e := service(protocol.SyntaxRelease, "")
	e.U64(s.id)
	_, _ = s.client.execute(ctx, &e)
	s.version = 0
	s.source = piecetree.Snapshot{}
	s.path, s.language, s.initialized = "", "", false
	s.captures = nil
	s.tokens = nil
	s.names = nil
	s.painter = syntax.Painter{}
}

func (s *Syntax) Language() string { return s.language }

func (s *Syntax) applyCaptureDelta[V piecetree.Value](d *protocol.Decoder, value V) error {
	source := piecetree.Text(value)
	prefix, removed, count := int(d.U32()), int(d.U32()), int(d.U32())
	if d.Err != nil || prefix < 0 || prefix > len(s.captures) || removed < 0 || removed > len(s.captures)-prefix || count < 0 || count > len(d.Buffer)/12 {
		return protocol.ErrProtocol
	}
	oldEnd := prefix + removed
	oldLen := len(s.captures)
	total := oldLen - removed + count
	shift := source.Len() - s.source.Len()
	s.captures = slices.Grow(s.captures, max(0, total-oldLen))
	// Move the retained suffix before decoding into its replacement gap. On a
	// malformed response Update releases the session, so no second full-sized
	// capture array is needed to stage the incoming ranges.
	s.captures = s.captures[:max(total, oldLen)]
	copy(s.captures[prefix+count:], s.captures[oldEnd:oldLen])
	s.captures = s.captures[:total]
	limit := int64(source.Len())
	last := uint32(0)
	if prefix != 0 {
		last = s.captures[prefix-1].End
		if int64(last) > limit {
			return protocol.ErrProtocol
		}
	}
	for i := prefix; i < prefix+count; i++ {
		r := syntax.TokenRange{Start: d.U32(), End: d.U32(), Kind: d.U32()}
		if uint64(r.Kind) > uint64(len(s.names)) || r.Start < last || r.End <= r.Start || int64(r.End) > limit {
			return protocol.ErrProtocol
		}
		if uint64(r.Kind) == uint64(len(s.names)) {
			s.names = append(s.names, syntax.Token{Capture: d.String(), Scopes: d.String()})
		}
		last = r.End
		s.captures[i] = r
	}
	if err := d.Done(); err != nil {
		return err
	}
	tail := s.captures[prefix+count:]
	if len(tail) != 0 {
		// The retained ranges were validated on receipt. A uniform shift
		// preserves their ordering, so only the two outer bounds can fail.
		if int64(tail[0].Start)+int64(shift) < int64(last) || int64(tail[len(tail)-1].End)+int64(shift) > limit {
			return protocol.ErrProtocol
		}
		if shift != 0 {
			for i := range tail {
				tail[i].Start += uint32(shift)
				tail[i].End += uint32(shift)
			}
		}
	}
	if cap(s.captures) > max(4096, total*4) {
		s.captures = slices.Clone(s.captures)
	}
	clear(s.tokens)
	s.tokens = s.tokens[:0]
	if cap(s.tokens) > max(4096, total*4) {
		s.tokens = nil
	}
	return nil
}
