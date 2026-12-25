package client

import (
	"context"

	"github.com/onix-engine/onix/text/piecetree"
	"github.com/pencode-labs/pencode/protocol"
)

func (c *Client) GitRepositories(ctx context.Context, root string) ([]string, error) {
	return c.IndexRepositories(ctx, root, 0)
}

// IndexRepositories verifies the Git markers found during a full index scan.
// Zero requests fresh discovery independently of any snapshot.
func (c *Client) IndexRepositories(ctx context.Context, root string, index uint64) ([]string, error) {
	e := service(protocol.GitRepositories, root)
	e.U64(index)
	d, err := c.execute(ctx, &e)
	if err != nil {
		return nil, err
	}
	count := d.U32()
	if count > 4096 || int(count) > len(d.Buffer)/4 {
		return nil, protocol.ErrProtocol
	}
	roots := make([]string, 0, count)
	for range count {
		roots = append(roots, d.String())
	}
	return roots, d.Done()
}

func (c *Client) Git(ctx context.Context, root string, args ...string) ([]byte, error) {
	e := service(protocol.GitCommand, root)
	e.U32(uint32(len(args)))
	for _, v := range args {
		e.String(v)
	}
	d, err := c.execute(ctx, &e)
	if err != nil {
		return nil, err
	}
	data := d.Bytes()
	if len(data) == 0 {
		data = nil
	}
	return data, d.Done()
}

func (c *Client) GitBlame(ctx context.Context, root, name string, source piecetree.Snapshot) ([]byte, error) {
	size := 16 + len(root) + len(name) + source.Len()
	reply, err := c.requestEncoded(ctx, protocol.Service, size, func(dst []byte) {
		e := protocol.Encoder{Buffer: dst[:0]}
		e.U32(uint32(protocol.GitBlame))
		e.String(root)
		e.String(name)
		e.U32(uint32(source.Len()))
		for chunk := range source.Chunks(0, source.Len()) {
			e.Buffer = append(e.Buffer, chunk...)
		}
	})
	if err != nil {
		return nil, err
	}
	d := protocol.Decoder{Buffer: reply}
	data := d.Bytes()
	return data, d.Done()
}

func (c *Client) GitRebasing(ctx context.Context, root string) (bool, error) {
	e := service(protocol.GitRebasing, root)
	d, err := c.execute(ctx, &e)
	if err != nil {
		return false, err
	}
	value := d.U32()
	if value > 1 {
		return false, protocol.ErrProtocol
	}
	return value != 0, d.Done()
}

// CheckGitIgnore uses Git's index and exclusion rules, including negation and
// global excludes. Paths are sent on stdin to avoid platform argv size limits.
func (c *Client) CheckGitIgnore(ctx context.Context, root string, paths []string, dst []bool) ([]bool, error) {
	if len(paths) == 0 {
		return dst[:0], nil
	}
	if len(paths) > protocol.IndexPageSize {
		return nil, protocol.ErrProtocol
	}
	// Size the complete page before acquiring its transport buffer.
	size := 12 + len(root) + 4*len(paths)
	for _, name := range paths {
		if len(name) > protocol.MaxMessage-size {
			return nil, protocol.ErrProtocol
		}
		size += len(name)
	}
	reply, err := c.requestEncoded(ctx, protocol.Service, size, func(dst []byte) {
		e := protocol.Encoder{Buffer: dst[:0]}
		e.U32(uint32(protocol.GitCheckIgnore))
		e.String(root)
		e.U32(uint32(len(paths)))
		for _, name := range paths {
			e.String(name)
		}
	})
	if err != nil {
		return nil, err
	}
	d := protocol.Decoder{Buffer: reply}
	if d.U32() != uint32(len(paths)) {
		return nil, protocol.ErrProtocol
	}
	dst = dst[:0]
	for range paths {
		ignored := d.U32()
		if ignored > 1 {
			return nil, protocol.ErrProtocol
		}
		dst = append(dst, ignored != 0)
	}
	return dst, d.Done()
}

func (c *Client) OpenGitSnapshot(ctx context.Context, root, revision string) (string, error) {
	e := service(protocol.GitSnapshotOpen, root)
	e.String(revision)
	d, err := c.execute(ctx, &e)
	if err != nil {
		return "", err
	}
	return d.String(), d.Done()
}

func (c *Client) CloseGitSnapshot(ctx context.Context, directory string) error {
	e := service(protocol.GitSnapshotClose, directory)
	_, err := c.execute(ctx, &e)
	return err
}
