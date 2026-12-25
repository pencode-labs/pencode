package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pencode-labs/pencode/internal/buffer"
	"github.com/pencode-labs/pencode/internal/parallel"
	"github.com/pencode-labs/pencode/internal/ripgrep"
	"github.com/pencode-labs/pencode/protocol"
	"github.com/pencode-labs/pencode/textsearch"
)

func (s *services) searchText(ctx context.Context, root string, d *protocol.Decoder, e *protocol.Encoder) error {
	directory, query := d.String(), d.String()
	filter := textsearch.ParseFileSuffixFilter(d.String())
	flags, count := d.U32(), d.U32()
	if directory == "" {
		directory = "."
	}
	if !fs.ValidPath(directory) || flags > 15 || count > 4096 {
		return protocol.ErrProtocol
	}
	documents := make(map[string][]byte, count)
	for range count {
		name, content := d.String(), d.Bytes()
		if !fs.ValidPath(name) {
			return protocol.ErrProtocol
		}
		documents[name] = content
	}
	if err := d.Done(); err != nil {
		return err
	}
	if query == "" || strings.IndexByte(query, 0) >= 0 && flags&4 == 0 {
		e.U32(0)
		e.U32(0)
		e.U32(0)
		return nil
	}
	p, err := textsearch.Compile(query, protocol.SearchOptions(flags))
	if err != nil {
		return err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer r.Close()
	// Walk from the registered workspace root. Only ripgrep's glob receives
	// the requested scope, so a directory symlink never becomes an explicit
	// command-line path that ripgrep would follow outside the workspace.
	excludePrefix := "!"
	args := []string{"--hidden", "--no-ignore", "--null", "--path-separator=/", "--max-filesize", strconv.Itoa(protocol.TextSearchFileLimit)}
	if directory != "." {
		local, err := filepath.Localize(directory)
		if err != nil {
			return err
		}
		info, err := r.Lstat(local)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("invalid search directory %q", directory)
		}
		prefix := "/" + globEscape.Replace(directory) + "/**"
		args = append(args, "--glob", prefix)
		excludePrefix = "!" + prefix + "/"
	}
	args = append(args, "--glob", excludePrefix+".git", "--glob", excludePrefix+"dist", "--glob", excludePrefix+"node_modules", "--iglob", protocol.BinarySearchGlob)
	literal, sensitive := p.DiskFilter()
	// With a suffix filter, check names before reading any file contents.
	if literal == "" || !filter.Empty() {
		args = append(args, "--files")
	} else {
		args = append(args, "--files-with-matches", "--multiline")
		args = append(args, textsearch.LiteralArgs(literal, sensitive)...)
	}
	args = append(args, "--", ".")
	result := searchResults{budget: 12}
	candidates := func(visit func(searchCandidate) error) error {
		err := ripgrep.Run(ctx, root, nil, args, func(out *bufio.Reader) error {
			return ripgrep.Records(out, func(record []byte) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				record = bytes.TrimPrefix(record, []byte("./"))
				if !filter.Matches(record) {
					return nil
				}
				name := string(record)
				if _, open := documents[name]; open {
					return nil
				}
				if !fs.ValidPath(name) || directory != "." && !strings.HasPrefix(name, directory+"/") {
					return protocol.ErrProtocol
				}
				return visit(searchCandidate{path: name, limit: result.remaining()})
			})
		})
		if err != nil {
			return err
		}
		// An open document replaces its disk version even when only one matches.
		for name, content := range documents {
			if err := ctx.Err(); err != nil {
				return err
			}
			if (directory == "." || strings.HasPrefix(name, directory+"/")) && filter.Matches(name) && !protocol.IsBinaryFile(name) {
				if err := visit(searchCandidate{path: name, content: content, limit: result.remaining()}); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if p.Literal() {
		var batch literalSearchBatch
		err = candidates(func(in searchCandidate) error {
			if !batch.add(r, in) {
				result.Skipped++
				return nil
			}
			if len(batch.data) >= protocol.TextSearchFileLimit || len(batch.docs) >= 256 {
				return batch.search(ctx, p, &result)
			}
			return nil
		})
		if err == nil {
			err = batch.search(ctx, p, &result)
		}
	} else {
		err = result.searchRegexp(ctx, r, p, candidates)
	}
	if err != nil {
		return err
	}
	result.encode(e)
	return nil
}

type searchCandidate struct {
	path    string
	content []byte // nil for a file on disk
	limit   int
}

func openSearchFile(r *os.Root, name string) (*os.File, int) {
	f, err := r.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, 0
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > protocol.TextSearchFileLimit {
		f.Close()
		return nil, 0
	}
	return f, int(info.Size())
}

func (batch *literalSearchBatch) add(r *os.Root, in searchCandidate) bool {
	if in.content != nil {
		if !searchableText(in.content) {
			return false
		}
		batch.reserve(len(in.content))
		batch.commit(in.path, append(batch.data, in.content...))
		return true
	}
	f, size := openSearchFile(r, in.path)
	if f == nil {
		return false
	}
	defer f.Close()
	return batch.read(in.path, f, size)
}

type regexpSearchSlot struct {
	data    *buffer.Buffer
	content []byte
	matches []textsearch.Match
	count   int
}

func (result *searchResults) searchRegexp(ctx context.Context, r *os.Root, p *textsearch.Pattern, candidates func(func(searchCandidate) error) error) error {
	slots := make([]regexpSearchSlot, parallel.Width())
	defer func() {
		for i := range slots {
			buffer.Put(slots[i].data)
		}
	}()
	return parallel.Ordered(ctx, slots, candidates, func(in searchCandidate, slot *regexpSearchSlot) {
		slot.count = -1
		content := in.content
		if content == nil {
			f, size := openSearchFile(r, in.path)
			if f == nil {
				return
			}
			if slot.data == nil {
				slot.data = buffer.Get(size + 1)
			}
			err := slot.data.ReadAll(f, size, protocol.TextSearchFileLimit)
			f.Close()
			if err != nil {
				return
			}
			content = slot.data.Bytes
		}
		if !searchableText(content) || ctx.Err() != nil {
			return
		}
		slot.content = content
		slot.matches, slot.count = p.FindRange(content, slot.matches, 0, len(content), in.limit, true)
	}, func(in searchCandidate, slot *regexpSearchSlot) error {
		if slot.count < 0 {
			result.Skipped++
			return nil
		}
		// Earlier files may have consumed part of this slot's preview budget.
		shown := min(len(slot.matches), result.remaining())
		return result.record(in.path, slot.content, slot.matches[:shown], slot.count)
	})
}

func searchableText(content []byte) bool {
	return bytes.IndexByte(content, 0) < 0 && utf8.Valid(content)
}

var globEscape = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`, "]", `\]`, "{", `\{`, "}", `\}`)

type searchResults struct {
	scratch []textsearch.Match
	protocol.SearchResult
	shown, budget int
}

func (result *searchResults) remaining() int { return protocol.TextSearchLimit - result.shown }

func (result *searchResults) record(name string, content []byte, displayed []textsearch.Match, count int) error {
	if count == 0 {
		return nil
	}
	if len(result.Files) == protocol.TextSearchFilesLimit {
		return fmt.Errorf("搜索文件过多，请缩小文件夹范围")
	}
	if count+result.shown > protocol.TextSearchLimit {
		result.Truncated = true
	}
	digest := sha256.Sum256(content)
	file := protocol.SearchFile{Path: name, Digest: string(digest[:]), Count: count}
	file.SetPreviews(content, displayed)
	result.shown += len(displayed)
	result.budget += len(file.Path) + len(file.Digest) + 16
	for _, match := range file.Matches {
		result.budget += 24 + len(match.Preview)
	}
	if result.budget > protocol.MaxMessage-4096 {
		return fmt.Errorf("搜索结果过大，请缩小文件夹范围")
	}
	result.Files = append(result.Files, file)
	return nil
}

func (result *searchResults) encode(e *protocol.Encoder) {
	slices.SortFunc(result.Files, func(a, b protocol.SearchFile) int { return strings.Compare(a.Path, b.Path) })
	if result.Truncated {
		e.U32(1)
	} else {
		e.U32(0)
	}
	e.U32(uint32(result.Skipped))
	e.U32(uint32(len(result.Files)))
	for _, f := range result.Files {
		e.String(f.Path)
		e.String(f.Digest)
		e.U32(uint32(f.Count))
		e.U32(uint32(len(f.Matches)))
		for _, m := range f.Matches {
			e.U32(uint32(m.Start))
			e.U32(uint32(m.End))
			e.U32(uint32(m.Line))
			e.U32(uint32(m.Column))
			e.U32(uint32(m.PreviewStart))
			e.String(m.Preview)
		}
	}
}
