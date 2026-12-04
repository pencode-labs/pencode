package client

import (
	"context"

	"github.com/pencode-labs/pencode/protocol"
)

func (c *Client) OpenIndex(ctx context.Context, root string) (uint64, error) {
	return c.RescanIndex(ctx, root, 0)
}

// RefreshIndex reuses the previous snapshot and rereads directories reported by
// the native watcher. A missing or invalid snapshot is rebuilt in full.
func (c *Client) RefreshIndex(ctx context.Context, root string, previous uint64) (uint64, error) {
	return c.openIndex(ctx, root, previous, false)
}

// RescanIndex verifies the whole workspace on disk while previous remains queryable.
func (c *Client) RescanIndex(ctx context.Context, root string, previous uint64) (uint64, error) {
	return c.openIndex(ctx, root, previous, true)
}

func (c *Client) openIndex(ctx context.Context, root string, previous uint64, full bool) (uint64, error) {
	e := service(protocol.IndexOpen, root)
	e.U64(previous)
	if full {
		e.U32(1)
	} else {
		e.U32(0)
	}
	d, err := c.execute(ctx, &e)
	if err != nil {
		return 0, err
	}
	id := d.U64()
	return id, d.Done()
}
func (c *Client) IndexPage(ctx context.Context, id uint64, offset int, dst []protocol.IndexEntry) ([]protocol.IndexEntry, bool, string, error) {
	e := service(protocol.IndexNext, "")
	e.U64(id)
	e.U32(uint32(offset))
	d, err := c.execute(ctx, &e)
	if err != nil {
		return dst[:0], false, "", err
	}
	done, message, count := d.U32() != 0, d.String(), d.U32()
	if count > protocol.IndexPageSize {
		return nil, false, "", protocol.ErrProtocol
	}
	dst = decodeIndexEntries(&d, count, dst[:0])
	return dst, done, message, d.Done()
}

func decodeIndexEntries(d *protocol.Decoder, count uint32, dst []protocol.IndexEntry) []protocol.IndexEntry {
	for range count {
		name, depth, directory := d.String(), d.U32(), d.U32()
		if d.Err != nil || depth > protocol.IndexDepthLimit || directory > 1 {
			d.Err = protocol.ErrProtocol
			return nil
		}
		dst = append(dst, protocol.IndexEntry{Path: name, Depth: uint16(depth), Directory: directory != 0})
	}
	return dst
}

// IndexDelta returns nil edits when the visible baseline requires full paging.
// An empty non-nil edit list confirms an unchanged snapshot.
func (c *Client) IndexDelta(ctx context.Context, id, previous uint64, rows int) ([]protocol.IndexEdit, []protocol.IndexEntry, error) {
	if previous == 0 || rows < 0 || rows > protocol.IndexEntryLimit {
		return nil, nil, protocol.ErrProtocol
	}
	e := service(protocol.IndexDelta, "")
	e.U64(id)
	e.U64(previous)
	e.U32(uint32(rows))
	d, err := c.execute(ctx, &e)
	if err != nil {
		return nil, nil, err
	}
	return decodeIndexDelta(&d, rows)
}

func decodeIndexDelta(d *protocol.Decoder, rows int) ([]protocol.IndexEdit, []protocol.IndexEntry, error) {
	available := d.U32()
	if available == 0 {
		return nil, nil, d.Done()
	}
	count := d.U32()
	if available != 1 || count > protocol.IndexPageSize {
		return nil, nil, protocol.ErrProtocol
	}
	edits := make([]protocol.IndexEdit, 0, count)
	var entries []protocol.IndexEntry
	var end uint32
	resultRows := rows
	for range count {
		start, removed, inserted := d.U32(), d.U32(), d.U32()
		if start < end || start > uint32(rows) || removed > uint32(rows)-start || inserted > uint32(protocol.IndexPageSize-len(entries)) || (removed == 0 && inserted == 0) {
			return nil, nil, protocol.ErrProtocol
		}
		entries = decodeIndexEntries(d, inserted, entries)
		if d.Err != nil {
			return nil, nil, d.Err
		}
		edits = append(edits, protocol.IndexEdit{Start: int(start), Removed: int(removed), Inserted: int(inserted)})
		end = start + removed
		resultRows += int(inserted) - int(removed)
	}
	if resultRows > protocol.IndexEntryLimit {
		return nil, nil, protocol.ErrProtocol
	}
	if err := d.Done(); err != nil {
		return nil, nil, err
	}
	return edits, entries, nil
}

func (c *Client) CloseIndex(ctx context.Context, id uint64) error {
	e := service(protocol.IndexClose, "")
	e.U64(id)
	d, err := c.execute(ctx, &e)
	if err != nil {
		return err
	}
	return d.Done()
}
func (c *Client) SearchPaths(ctx context.Context, id uint64, query string, directories bool, preferred []string) ([]string, error) {
	e := service(protocol.PathSearch, "")
	e.U64(id)
	e.String(query)
	if directories {
		e.U32(1)
	} else {
		e.U32(0)
	}
	e.U32(uint32(len(preferred)))
	for _, v := range preferred {
		e.String(v)
	}
	d, err := c.execute(ctx, &e)
	if err != nil {
		return nil, err
	}
	n := d.U32()
	if n > 128 {
		return nil, protocol.ErrProtocol
	}
	paths := make([]string, n)
	for i := range paths {
		paths[i] = d.String()
	}
	return paths, d.Done()
}
