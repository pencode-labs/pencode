package lsp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"strconv"
	"unicode/utf8"

	"github.com/onix-engine/onix/text/piecetree"
)

const documentStreamBuffer = 32 << 10

// Large notifications queue an immutable snapshot; only the ordered connection
// writer owns the bounded encoding buffer.
func (c *Conn) notifyDocumentText(ctx context.Context, method string, uri URI, language string, version int, value piecetree.Snapshot, start, end int, change *Range) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return c.Err()
	default:
	}
	data := messageBuffers.Get().(*bytes.Buffer)
	data.Grow(256)
	data.WriteString(`{"jsonrpc":"2.0","method":`)
	writeJSONText(data, piecetree.FromString(method), 0, len(method))
	data.WriteString(`,"params":{"textDocument":{"uri":`)
	writeJSONText(data, piecetree.FromString(string(uri)), 0, len(uri))
	var scratch [32]byte
	var suffix string
	switch method {
	case "textDocument/didOpen":
		suffix = "}}}"
		data.WriteString(`,"languageId":`)
		writeJSONText(data, piecetree.FromString(language), 0, len(language))
		data.WriteString(`,"version":`)
		data.Write(strconv.AppendInt(scratch[:0], int64(version), 10))
		data.WriteString(`,"text":`)
	case "textDocument/didChange":
		suffix = "}]}}"
		data.WriteString(`,"version":`)
		data.Write(strconv.AppendInt(scratch[:0], int64(version), 10))
		data.WriteString(`},"contentChanges":[{`)
		if change != nil {
			data.WriteString(`"range":{"start":`)
			writeJSONPosition(data, change.Start)
			data.WriteString(`,"end":`)
			writeJSONPosition(data, change.End)
			data.WriteString(`},`)
		}
		data.WriteString(`"text":`)
	case "textDocument/didSave":
		suffix = "}}"
		data.WriteString(`},"text":`)
	default:
		releaseMessage(data)
		return errors.New("lsp: invalid document notification")
	}
	packet := outbound{data: data}
	room := MaxMessage - data.Len() - len(suffix)
	if end-start+2 > room {
		releaseMessage(data)
		return errors.New("lsp: message too large")
	}
	if end-start > documentStreamBuffer {
		size := jsonTextSize(value, start, end)
		if size > room {
			releaseMessage(data)
			return errors.New("lsp: message too large")
		}
		packet.source, packet.start, packet.end = value, start, end
		packet.size, packet.suffix = data.Len()+size+len(suffix), suffix
	} else {
		writeJSONText(data, value, start, end)
		data.WriteString(suffix)
		if data.Len() > MaxMessage {
			releaseMessage(data)
			return errors.New("lsp: message too large")
		}
	}
	return c.enqueue(ctx, packet)
}

func (w *Writer) writePacket(p outbound) error {
	if p.size == 0 {
		return w.Write(p.data.Bytes())
	}
	if err := w.writeHeader(p.size); err != nil {
		return err
	}
	if w.stream == nil {
		w.stream = bufio.NewWriterSize(frameWriter{w.Target}, documentStreamBuffer)
	}
	if _, err := w.stream.Write(p.data.Bytes()); err != nil {
		return err
	}
	writeJSONText(w.stream, p.source, p.start, p.end)
	if _, err := w.stream.WriteString(p.suffix); err != nil {
		return err
	}
	return w.stream.Flush()
}

// Empty entries are copied verbatim. Both passes use the same JSON escaping.
var jsonASCIIEscapes = [utf8.RuneSelf]string{
	0x00: `\u0000`, 0x01: `\u0001`, 0x02: `\u0002`, 0x03: `\u0003`,
	0x04: `\u0004`, 0x05: `\u0005`, 0x06: `\u0006`, 0x07: `\u0007`,
	0x08: `\b`, 0x09: `\t`, 0x0a: `\n`, 0x0b: `\u000b`,
	0x0c: `\f`, 0x0d: `\r`, 0x0e: `\u000e`, 0x0f: `\u000f`,
	0x10: `\u0010`, 0x11: `\u0011`, 0x12: `\u0012`, 0x13: `\u0013`,
	0x14: `\u0014`, 0x15: `\u0015`, 0x16: `\u0016`, 0x17: `\u0017`,
	0x18: `\u0018`, 0x19: `\u0019`, 0x1a: `\u001a`, 0x1b: `\u001b`,
	0x1c: `\u001c`, 0x1d: `\u001d`, 0x1e: `\u001e`, 0x1f: `\u001f`,
	'"': `\"`, '\\': `\\`, '<': `\u003c`, '>': `\u003e`, '&': `\u0026`,
}

func jsonUnicodeEscape(s string) (string, int) {
	r, width := utf8.DecodeRuneInString(s)
	switch r {
	case '\u2028':
		return `\u2028`, width
	case '\u2029':
		return `\u2029`, width
	case utf8.RuneError:
		if width == 1 {
			return `\ufffd`, width
		}
	}
	return "", width
}

func jsonTextSize(value piecetree.Snapshot, start, end int) int {
	size := 2
	for part := range value.Chunks(start, end) {
		for i := 0; i < len(part); {
			if b := part[i]; b < utf8.RuneSelf {
				size += max(1, len(jsonASCIIEscapes[b]))
				i++
			} else {
				escape, width := jsonUnicodeEscape(part[i:])
				size += max(width, len(escape))
				i += width
			}
		}
	}
	return size
}

func writeJSONPosition(data *bytes.Buffer, p Position) {
	var scratch [32]byte
	data.WriteString(`{"line":`)
	data.Write(strconv.AppendInt(scratch[:0], int64(p.Line), 10))
	data.WriteString(`,"character":`)
	data.Write(strconv.AppendInt(scratch[:0], int64(p.Character), 10))
	data.WriteByte('}')
}
func writeJSONText[W interface {
	WriteByte(byte) error
	WriteString(string) (int, error)
}](data W, value piecetree.Snapshot, start, end int) {
	data.WriteByte('"')
	for part := range value.Chunks(start, end) {
		begin := 0
		for i := 0; i < len(part); {
			var escape string
			width := 1
			if b := part[i]; b < utf8.RuneSelf {
				escape = jsonASCIIEscapes[b]
			} else {
				escape, width = jsonUnicodeEscape(part[i:])
			}
			if escape != "" {
				if begin < i {
					data.WriteString(part[begin:i])
				}
				data.WriteString(escape)
				begin = i + width
			}
			i += width
		}
		if begin < len(part) {
			data.WriteString(part[begin:])
		}
	}
	data.WriteByte('"')
}
