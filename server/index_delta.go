package server

import (
	"context"

	"github.com/pencode-labs/pencode/protocol"
)

// Reconciliation already knows each retained range in both snapshots. Only
// keep the gaps, bounded to a single page of edits and inserted entries.
type indexDelta struct {
	edits                    []protocol.IndexEdit
	base                     uint64
	oldEnd, newEnd, inserted int
}

func (p *indexDelta) keep(oldStart, newStart, count int) {
	if p.base == 0 {
		return
	}
	removed, inserted := oldStart-p.oldEnd, newStart-p.newEnd
	if removed != 0 || inserted != 0 {
		if len(p.edits) == protocol.IndexPageSize || p.inserted+inserted > protocol.IndexPageSize {
			*p = indexDelta{}
			return
		}
		p.edits = append(p.edits, protocol.IndexEdit{Start: p.oldEnd, Removed: removed, Inserted: inserted})
		p.inserted += inserted
	}
	p.oldEnd, p.newEnd = oldStart+count, newStart+count
}

func encodeIndexEntries(e *protocol.Encoder, entries []indexEntry) {
	for _, entry := range entries {
		entry.encodePath(e)
		e.U32(uint32(entry.depth()))
		e.U32(boolNumber(entry.isDir()))
	}
}

func (p *serviceIndex) writeDelta(ctx context.Context, d *protocol.Decoder, e *protocol.Encoder) error {
	base, rows := d.U64(), d.U32()
	if base == 0 || rows > protocol.IndexEntryLimit || d.Done() != nil {
		return protocol.ErrProtocol
	}
	for {
		p.mu.Lock()
		done, changed := p.done, p.changed
		p.mu.Unlock()
		if done {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
	// Completion publishes immutable entries and edit metadata together.
	if p.err != nil {
		return p.err
	}
	if p.patch.base != base || p.patch.oldEnd != int(rows) {
		e.U32(0)
		return nil
	}
	e.U32(1)
	e.U32(uint32(len(p.patch.edits)))
	shift := 0
	for _, edit := range p.patch.edits {
		e.U32(uint32(edit.Start))
		e.U32(uint32(edit.Removed))
		e.U32(uint32(edit.Inserted))
		start := edit.Start + shift
		encodeIndexEntries(e, p.entries[start:start+edit.Inserted])
		shift += edit.Inserted - edit.Removed
	}
	return nil
}
