package server

import (
	"context"
	"encoding/binary"
	"io"
	"sync"
	"weak"

	"github.com/pencode-labs/pencode/protocol"
)

type streamBuffer [protocol.ChunkSize]byte

type serviceChunk struct {
	err    error
	data   *streamBuffer
	buffer weak.Pointer[streamBuffer]
	n      int
}

func acquireChunk(buffer weak.Pointer[streamBuffer]) serviceChunk {
	data := buffer.Value()
	if data == nil {
		data = new(streamBuffer)
		buffer = weak.Make(data)
	}
	return serviceChunk{data: data, buffer: buffer}
}

type readOnlyStream struct{ io.ReadCloser }

func (readOnlyStream) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

type serviceStream struct {
	waitErr              error
	process              io.ReadWriteCloser
	readerDone, waitDone chan struct{}
	related              *serviceStream
	ready                chan serviceChunk
	available            chan weak.Pointer[streamBuffer]
	done                 chan struct{}
	root                 string
	extension            uint64
	once                 sync.Once
	readMu, writeMu      sync.Mutex
	ended                bool
}

func newServiceStream(ctx context.Context, p io.ReadWriteCloser, related *serviceStream) *serviceStream {
	const chunks = protocol.StreamWindow / protocol.ChunkSize
	s := &serviceStream{process: p, related: related, ready: make(chan serviceChunk, chunks), available: make(chan weak.Pointer[streamBuffer], chunks), done: make(chan struct{}), readerDone: make(chan struct{}), waitDone: make(chan struct{})}
	if p, ok := p.(interface{ Wait() error }); ok {
		go func() { defer close(s.waitDone); s.waitErr = p.Wait() }()
	} else {
		close(s.waitDone)
	}
	go func() {
		defer close(s.readerDone)
		stop := context.AfterFunc(ctx, s.close)
		defer stop()
		allocated := 0
		for {
			var buffer weak.Pointer[streamBuffer]
			// Grow only on backlog. Returned buffers remain reusable until GC.
			if allocated < chunks && len(s.available) == 0 {
				allocated++
			} else {
				select {
				case <-s.done:
					_, _ = io.Copy(io.Discard, p)
					return
				case buffer = <-s.available:
				}
			}
			chunk := acquireChunk(buffer)
			chunk.n, chunk.err = p.Read(chunk.data[:])
			if chunk.n == 0 && chunk.err == nil {
				chunk.err = io.ErrNoProgress
			}
			ended := chunk.err != nil
			select {
			case <-s.done:
				_, _ = io.Copy(io.Discard, p)
				return
			case s.ready <- chunk:
			}
			if ended {
				return
			}
		}
	}()
	return s
}
func (s *serviceStream) read(ctx context.Context, reply *serviceReply) error {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	if s.ended {
		e := reply.encoder()
		e.U32(1)
		e.Bytes(nil)
		return nil
	}
	// Wait for the first bytes only. Drain already available chunks without
	// delaying interactive shell output to fill the bulk transfer window.
	var chunk serviceChunk
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		e := reply.encoder()
		e.U32(1)
		e.Bytes(nil)
		return nil
	case chunk = <-s.ready:
	}
	e := reply.encoder()
	header := len(e.Buffer)
	e.U32(0)
	e.U32(0)
	end := header + 8 + protocol.StreamWindow
	for {
		s.ended = chunk.err != nil
		e.Buffer = append(e.Buffer, chunk.data[:chunk.n]...)
		s.available <- chunk.buffer
		if s.ended || len(e.Buffer)+protocol.ChunkSize > end {
			break
		}
		select {
		case chunk = <-s.ready:
			continue
		default:
		}
		break
	}
	if s.ended {
		binary.LittleEndian.PutUint32(e.Buffer[header:], 1)
	}
	binary.LittleEndian.PutUint32(e.Buffer[header+4:], uint32(len(e.Buffer)-header-8))
	return nil
}
func (s *serviceStream) close() {
	s.once.Do(func() {
		close(s.done)
		_ = s.process.Close()
		<-s.readerDone
		<-s.waitDone
		if s.related != nil {
			s.related.close()
		}
	})
}
