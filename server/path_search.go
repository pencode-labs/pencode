package server

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"strings"

	"github.com/pencode-labs/pencode/internal/ripgrep"
	"github.com/pencode-labs/pencode/protocol"
)

// Stream the immutable index in tree order, preserving the snapshot selected
// by the client. NUL separates paths even when a filename contains a newline.
type indexPaths struct {
	parts       [3]string
	entries     []indexEntry
	directories bool
}

func (r *indexPaths) Read(buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		for i, part := range r.parts {
			used := copy(buf[n:], part)
			r.parts[i] = part[used:]
			n += used
			if n == len(buf) {
				return n, nil
			}
		}
		if len(r.entries) == 0 {
			return n, io.EOF
		}
		entry := r.entries[0]
		r.entries = r.entries[1:]
		if !entry.directory.treeOnly && (!entry.isDir() || r.directories) {
			r.parts = [3]string{entry.directory.prefix, entry.filename, "\x00"}
		}
	}
	return n, nil
}

func (p *serviceIndex) searchPaths(ctx context.Context, d *protocol.Decoder, e *protocol.Encoder) error {
	query := strings.ReplaceAll(d.String(), `\`, "/")
	directories := d.U32()
	root := strings.TrimRight(strings.ReplaceAll(p.root, `\`, "/"), "/")
	if len(query) > len(root) && query[len(root)] == '/' && strings.EqualFold(query[:len(root)], root) {
		query = query[len(root)+1:]
	}
	count := d.U32()
	if count > 128 || directories > 1 {
		return protocol.ErrProtocol
	}
	preferred := make(map[string]int, count)
	includeDirs := directories != 0 && query != ""
	for i := range count {
		name := d.String()
		preferred[name] = int(i)
		includeDirs = includeDirs || directories != 0 && strings.HasSuffix(name, "/")
	}
	if err := d.Done(); err != nil {
		return err
	}
	if strings.IndexByte(query, 0) >= 0 {
		e.U32(0)
		return nil
	}
	p.mu.Lock()
	paths := indexPaths{entries: p.entries, directories: includeDirs}
	p.mu.Unlock()

	leaf := strings.TrimSuffix(query, "/")
	leaf = leaf[strings.LastIndexByte(leaf, '/')+1:]
	var exact, ranked, other [128]string
	n, recent, exactCount := 0, 0, 0
	args := []string{"--null-data", "--fixed-strings", "--ignore-case", "--text", "--encoding=none"}
	if count == 0 && !paths.directories {
		args = append(args, "--max-count=128")
	}
	args = append(args, "-e", query, "--", "-")
	err := ripgrep.Run(ctx, "", &paths, args, func(r *bufio.Reader) error {
		return ripgrep.Records(r, func(path []byte) error {
			dir, folder := bytes.CutSuffix(path, []byte("/"))
			if folder && leaf != "" && bytes.EqualFold(dir[bytes.LastIndexByte(dir, '/')+1:], []byte(leaf)) {
				if exactCount < len(exact) {
					exact[exactCount] = string(path)
					exactCount++
				}
			} else if i, ok := preferred[string(path)]; ok {
				ranked[i] = string(path)
				recent++
			} else if n < len(other) && (!folder || query != "") {
				other[n] = string(path)
				n++
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	remaining := min(len(other), exactCount+recent+n)
	e.U32(uint32(remaining))
	for _, name := range exact[:exactCount] {
		e.String(name)
	}
	remaining -= exactCount
	for _, name := range ranked[:count] {
		if remaining == 0 {
			break
		}
		if name != "" {
			e.String(name)
			remaining--
		}
	}
	for _, name := range other[:remaining] {
		e.String(name)
	}
	return nil
}
