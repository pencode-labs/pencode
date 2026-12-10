package workspace

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"slices"
	"sort"
	"unicode/utf8"

	"github.com/pencode-labs/pencode/internal/buffer"
	"github.com/pencode-labs/pencode/protocol"
)

const pagedPieceSpareLimit = 256
const fileLineStride = protocol.TextPageSize

type fileLinePosition struct {
	offset, line, column uint64
}

// Pieces reference the original file or an append-only edit spool. Neither
// opening nor saving retains a copy of the entire file in the Go heap.
type filePiece struct {
	// Negative offsets are complemented positions in the edit spool.
	// end is the exclusive logical offset, making pieces a searchable index.
	offset, end int64
}

type pagedDocument struct {
	file, edits *os.File
	info        fs.FileInfo
	pieces      []filePiece
	lineIndex   []fileLinePosition
	lineCursor  fileLinePosition
	size        int64
	editEnd     int64
	forced      bool
}

func (p *pagedDocument) close() {
	_ = p.file.Close()
	if p.edits != nil {
		name := p.edits.Name()
		_ = p.edits.Close()
		_ = os.Remove(name)
	}
}

func (p *pagedDocument) readAt(dst []byte, offset int64) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	n := 0
	for i := p.pieceAt(offset); i < len(p.pieces); i++ {
		piece := p.pieces[i]
		start := int64(0)
		if i > 0 {
			start = p.pieces[i-1].end
		}
		f := p.file
		position := piece.offset
		if position < 0 {
			f = p.edits
			position = ^position
		}
		count := min(int64(len(dst)-n), piece.end-offset)
		read, err := f.ReadAt(dst[n:n+int(count)], position+offset-start)
		n += read
		if err != nil {
			return n, err
		}
		if n == len(dst) {
			return n, nil
		}
		offset = piece.end
	}
	return n, io.EOF
}

func (p *pagedDocument) replace(start, end int64, text string) error {
	if start == end && text == "" {
		return nil
	}
	var inserted filePiece
	if text != "" {
		if p.edits == nil {
			var err error
			p.edits, err = os.CreateTemp("", "pencode-edits-*")
			if err != nil {
				return err
			}
		}
		offset := p.editEnd
		n, err := p.edits.WriteString(text)
		p.editEnd += int64(n)
		if err != nil {
			return err
		}
		inserted = filePiece{offset: ^offset, end: start + int64(len(text))}
	}
	first, last := p.pieceAt(start), p.pieceAt(end)
	left, right := first, min(last+1, len(p.pieces))
	delta := int64(len(text)) - (end - start)
	var storage [5]filePiece
	// Reconcile both neighbours with the edited prefix, insertion and suffix.
	// Equal-length edits leave the tail's cumulative offsets unchanged.
	parts := storage[:0]
	base := int64(0)
	if left > 0 {
		left--
		if left > 0 {
			base = p.pieces[left-1].end
		}
		parts = appendFilePiece(parts, p.pieces[left], base)
	}
	if first < len(p.pieces) {
		prefix := p.pieces[first]
		prefix.end = start
		parts = appendFilePiece(parts, prefix, base)
	}
	if text != "" {
		parts = appendFilePiece(parts, inserted, base)
	}
	if last < len(p.pieces) {
		position := int64(0)
		if last > 0 {
			position = p.pieces[last-1].end
		}
		suffix := p.pieces[last]
		suffix.offset = suffix.advance(end - position)
		suffix.end += delta
		parts = appendFilePiece(parts, suffix, base)
	}
	if right < len(p.pieces) {
		next := p.pieces[right]
		next.end += delta
		parts = appendFilePiece(parts, next, base)
		right++
	}
	length := left + len(parts) + len(p.pieces) - right
	pieces := slices.Grow(p.pieces, max(0, length-len(p.pieces)))[:length]
	copy(pieces[left+len(parts):], p.pieces[right:])
	copy(pieces[left:], parts)
	if delta != 0 {
		for i := left + len(parts); i < len(pieces); i++ {
			pieces[i].end += delta
		}
	}
	p.pieces = pieces
	p.size += delta
	// Prefix counts at or before the first changed byte are still valid.
	p.lineIndex = p.lineIndex[:min(uint64(len(p.lineIndex)), uint64(start)/fileLineStride)]
	if p.lineCursor.offset > uint64(start) {
		p.lineCursor = fileLinePosition{}
	}
	return nil
}

func (p *pagedDocument) pieceAt(offset int64) int {
	return sort.Search(len(p.pieces), func(i int) bool { return p.pieces[i].end > offset })
}

func (piece filePiece) advance(n int64) int64 {
	if piece.offset < 0 {
		return piece.offset - n
	}
	return piece.offset + n
}

func appendFilePiece(pieces []filePiece, next filePiece, base int64) []filePiece {
	start := base
	if len(pieces) != 0 {
		start = pieces[len(pieces)-1].end
	}
	if next.end == start {
		return pieces
	}
	if n := len(pieces); n > 0 {
		last := &pieces[n-1]
		previous := base
		if n > 1 {
			previous = pieces[n-2].end
		}
		if last.advance(last.end-previous) == next.offset {
			last.end = next.end
			return pieces
		}
	}
	return append(pieces, next)
}

func (p *pagedDocument) check(root *os.Root, name string) error {
	info, err := root.Stat(name)
	if err != nil {
		return err
	}
	if !os.SameFile(info, p.info) || info.Size() != p.info.Size() || !info.ModTime().Equal(p.info.ModTime()) {
		return failure(protocol.Conflict, "文件已被其他程序修改，请重新加载")
	}
	return nil
}

func (p *pagedDocument) pageBoundary(offset uint64) (uint64, error) {
	if offset == 0 || offset == uint64(p.size) {
		return offset, nil
	}
	var edge [utf8.UTFMax]byte
	back := min(offset, utf8.UTFMax-1)
	if _, err := p.readAt(edge[:back+1], int64(offset-back)); err != nil {
		return 0, err
	}
	if edge[back] == '\n' && edge[back-1] == '\r' {
		return offset - 1, nil
	}
	for back > 0 && !utf8.RuneStart(edge[back]) {
		back--
		offset--
	}
	return offset, nil
}

func (p *pagedDocument) readPage(offset uint64, before bool) (string, protocol.DocumentPage, error) {
	size := uint64(p.size)
	start, err := p.pageBoundary(min(offset, size))
	if err != nil {
		return "", protocol.DocumentPage{}, err
	}
	// A page is intentionally bounded even for a single multi-gigabyte line.
	length := min(uint64(protocol.TextPageSize+1), size-start)
	if before {
		length = min(start, protocol.TextPageSize)
		start -= length
	}
	storage := buffer.Get(int(length))
	defer buffer.Put(storage)
	data := storage.Bytes
	if _, err := p.readAt(data, int64(start)); err != nil {
		return "", protocol.DocumentPage{}, err
	}
	if before && start > 0 {
		// A backward read must end exactly where the next page begins.
		first := 0
		if newline := bytes.IndexByte(data[:len(data)/2], '\n'); newline >= 0 {
			first = newline + 1
		} else {
			for first < len(data) && !utf8.RuneStart(data[first]) {
				first++
			}
		}
		start += uint64(first)
		data = data[first:]
	} else if !before && len(data) > protocol.TextPageSize {
		end := protocol.TextPageSize
		for end > 0 && !utf8.RuneStart(data[end]) {
			end--
		}
		// Prefer a complete line while keeping long lines bounded.
		if newline := bytes.LastIndexByte(data[:end], '\n'); newline >= end/2 {
			end = newline + 1
		}
		if end > 0 && data[end-1] == '\r' && data[end] == '\n' {
			end--
		}
		data = data[:end]
	}
	if !p.forced && (bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)) {
		return "", protocol.DocumentPage{}, errUnsupportedText
	}
	if p.forced && !utf8.Valid(data) {
		return "", protocol.DocumentPage{}, failure(protocol.Invalid, "此分段使用不支持的文本编码")
	}
	position, err := p.linePosition(start)
	if err != nil {
		return "", protocol.DocumentPage{}, err
	}
	page := protocol.DocumentPage{Offset: start, Size: size, Line: position.line, Column: position.column, Paged: true}
	p.indexLines(&position, data)
	p.lineCursor = position
	return string(data), page, nil
}

// Build sparse positions only as far as reads reach. Sequential reads reuse
// the previous page's end, while revisits read from the nearest checkpoint.
func (p *pagedDocument) linePosition(offset uint64) (fileLinePosition, error) {
	var position fileLinePosition
	if block := min(offset/fileLineStride, uint64(len(p.lineIndex))); block > 0 {
		position = p.lineIndex[block-1]
	}
	if p.lineCursor.offset > position.offset && p.lineCursor.offset <= offset {
		position = p.lineCursor
	}
	if position.offset == offset {
		return position, nil
	}
	scratch := buffer.Get(int(min(fileLineStride, offset-position.offset)))
	defer buffer.Put(scratch)
	for position.offset < offset {
		data := scratch.Bytes[:min(uint64(len(scratch.Bytes)), offset-position.offset)]
		if _, err := p.readAt(data, int64(position.offset)); err != nil {
			return fileLinePosition{}, err
		}
		p.indexLines(&position, data)
	}
	return position, nil
}

func (p *pagedDocument) indexLines(position *fileLinePosition, data []byte) {
	for len(data) > 0 {
		remaining := fileLineStride - position.offset%fileLineStride
		count := min(uint64(len(data)), remaining)
		part := data[:count]
		if lines := bytes.Count(part, []byte{'\n'}); lines != 0 {
			position.line += uint64(lines)
			position.column = 0
			part = part[bytes.LastIndexByte(part, '\n')+1:]
		}
		// Checkpoints can split a rune. Only its leading byte counts.
		for _, b := range part {
			if utf8.RuneStart(b) {
				position.column++
			}
		}
		position.offset += count
		if position.offset == uint64(len(p.lineIndex)+1)*fileLineStride {
			p.lineIndex = append(p.lineIndex, *position)
		}
		data = data[count:]
	}
}

func (s *Store) ReadDocument(id, version, offset uint64, before bool) (protocol.Document, error) {
	d := s.documents[id]
	if d == nil {
		return protocol.Document{}, failure(protocol.NotFound, "文档已关闭")
	}
	if version != d.version {
		return protocol.Document{}, failure(protocol.VersionMismatch, "文档版本已改变")
	}
	if d.paged == nil {
		return protocol.Document{}, failure(protocol.Invalid, "文档未分页")
	}
	if err := d.paged.check(d.project.root, d.path); err != nil {
		return protocol.Document{}, err
	}
	text, page, err := d.paged.readPage(offset, before)
	return protocol.Document{ID: id, Version: version, Content: text, Page: page}, err
}

// change uses absolute 64-bit page offsets; reading or cancelling a viewport
// never changes the target of a queued edit.
func (p *pagedDocument) change(offset uint64, start, end uint32, text string) error {
	if start > end || offset > uint64(p.size) || uint64(end) > uint64(p.size)-offset || !utf8.ValidString(text) {
		return failure(protocol.Invalid, "无效的 UTF-8 编辑范围")
	}
	var edge [1]byte
	for _, local := range [...]uint32{start, end} {
		position := offset + uint64(local)
		if position == uint64(p.size) {
			continue
		}
		if _, err := p.readAt(edge[:], int64(position)); err != nil {
			return err
		}
		if !utf8.RuneStart(edge[0]) {
			return failure(protocol.Invalid, "无效的 UTF-8 编辑范围")
		}
	}
	return p.replace(int64(offset)+int64(start), int64(offset)+int64(end), text)
}
