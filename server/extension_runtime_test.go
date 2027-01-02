package server

import (
	"bytes"
	"io"
	"net"
	"runtime"
	"slices"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/pencode-labs/pencode/peb"
)

func TestExtensionRuntimeShutdown(t *testing.T) {
	host, peer := net.Pipe()
	defer peer.Close()
	r := newExtensionRuntime(host, io.NopCloser(bytes.NewReader(nil)), io.Discard)
	defer r.Close()
	exited := make(chan error, 1)
	go func() { exited <- peb.Serve(peer, peer, peb.Contributions{}) }()

	view, _, err := r.open()
	if err != nil {
		t.Fatal(err)
	}
	hello, _ := peb.EncodeHello(nil, peb.Hello{Host: "test", Capabilities: peb.Capabilities})
	w, reader := peb.Writer{Target: view}, peb.Reader{Source: view}
	if err := w.Write(peb.Initialize, 1, hello); err != nil {
		t.Fatal(err)
	}
	if frame, err := reader.Read(); err != nil || frame.Kind != peb.Register {
		t.Fatalf("registration: %v, %v", frame.Kind, err)
	}
	r.Close()
	if err := <-exited; err != nil {
		t.Fatalf("extension exited with %v", err)
	}
}

func TestExtensionRuntimeCloseWithUnresponsivePeer(t *testing.T) {
	host, peer := net.Pipe()
	defer peer.Close()
	r := newExtensionRuntime(host, io.NopCloser(bytes.NewReader(nil)), io.Discard)
	done := make(chan struct{})
	go func() { r.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runtime close blocked on a peer that stopped reading")
	}
}

func TestExtensionSessionFramingWarmPathAllocatesNothing(t *testing.T) {
	r := extensionRuntime{writer: peb.Writer{Target: io.Discard}}
	s := extensionPipe{runtime: &r, id: 7}
	writer := peb.Writer{Target: &s}
	payload, _ := peb.EncodeHello(nil, peb.Hello{Host: "test", Capabilities: peb.Capabilities})
	if err := writer.Write(peb.Initialize, 1, payload); err != nil {
		t.Fatal(err)
	}
	if allocations := testing.AllocsPerRun(100, func() {
		if err := writer.Write(peb.Initialize, 1, payload); err != nil {
			panic(err)
		}
	}); allocations != 0 {
		t.Fatalf("cached session framing allocated %g times", allocations)
	}
}

func TestExtensionInputSplitAndCoalescedFrames(t *testing.T) {
	var input, want, got bytes.Buffer
	r := extensionRuntime{writer: peb.Writer{Target: &got}, sessions: make(map[uint32]*extensionPipe)}
	view, _, err := r.open()
	if err != nil {
		t.Fatal(err)
	}
	for _, dst := range []struct {
		wire    *bytes.Buffer
		session uint32
	}{{&input, 0}, {&want, view.id}} {
		w := peb.Writer{Target: dst.wire}
		if err := w.WriteSession(dst.session, peb.EditorRequest, 23, []byte("fragmented payload")); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteSession(dst.session, peb.Shutdown, 0, nil); err != nil {
			t.Fatal(err)
		}
	}
	for step := 1; step <= input.Len(); step++ {
		got.Reset()
		for chunk := range slices.Chunk(input.Bytes(), step) {
			part := bytes.Clone(chunk)
			if n, err := view.Write(part); n != len(part) || err != nil {
				t.Fatalf("chunk size %d: wrote %d, %v", step, n, err)
			}
			clear(part) // The caller can reuse a fragment as soon as Write returns.
		}
		if !bytes.Equal(got.Bytes(), want.Bytes()) {
			t.Fatalf("modified or lost frame at chunk size %d", step)
		}
	}
}

func TestExtensionStderrLabelsPartialLines(t *testing.T) {
	var logs extensionStderr
	logs.ready.L = &logs.mu
	a, b := logs.writer("codex"), logs.writer("other")
	_, _ = io.WriteString(a, "panic: ")
	_, _ = io.WriteString(a, "boom\nstack\npart")
	_, _ = io.WriteString(b, "warning\r\n")
	_, _ = io.WriteString(a, "tail")
	logs.finish()
	got, err := io.ReadAll(&extensionLogReader{logs: &logs.extensionLogs})
	if want := "[codex] panic: boom\n[codex] stack\n[codex] part\n[other] warning\r\n[codex] tail"; err != nil || string(got) != want {
		t.Fatalf("merged stderr: %q, %v", got, err)
	}
}

func TestExtensionStderrWarmWrites(t *testing.T) {
	var logs extensionStderr
	logs.ready.L = &logs.mu
	w := logs.writer("test")
	line := []byte("first\nsecond\n")
	_, _ = w.Write(bytes.Repeat(line, extensionLogLimit/len(line)))
	if n := testing.AllocsPerRun(1000, func() { _, _ = w.Write(line) }); n != 0 {
		t.Fatalf("stderr write allocated %v times", n)
	}
}

func TestExtensionStderrConcurrentWriters(t *testing.T) {
	var logs extensionStderr
	logs.ready.L = &logs.mu
	var writers sync.WaitGroup
	for _, id := range []string{"first", "second"} {
		writers.Go(func() {
			w := logs.writer(id)
			line := []byte(id + "\n")
			for range 100 {
				_, _ = w.Write(line)
			}
		})
	}
	writers.Wait()
	logs.finish()
	got, err := io.ReadAll(&extensionLogReader{logs: &logs.extensionLogs})
	if err != nil || bytes.Count(got, []byte("[first] first\n")) != 100 || bytes.Count(got, []byte("[second] second\n")) != 100 {
		t.Fatalf("interleaved extension output: %q, %v", got, err)
	}
}

func TestExtensionLogHistoryGrowsAndWraps(t *testing.T) {
	var logs extensionLogs
	logs.ready.L = &logs.mu
	reader := extensionLogReader{logs: &logs}
	var all []byte
	for _, size := range []int{0, 17, 31, 4096, extensionLogLimit - 100, 100, extensionLogLimit + 19, 23} {
		data := make([]byte, size)
		for i := range data {
			data[i] = byte((len(all) + i) % 251)
		}
		all = append(all, data...)
		offset := int(reader.offset)
		if n, err := logs.Write(data); err != nil || n != size {
			t.Fatalf("log write: %d, %v", n, err)
		}
		if len(all) < 1024 && cap(logs.data) > 1024 {
			t.Fatalf("%d bytes of logs reserved %d bytes", len(all), cap(logs.data))
		}
		offset = max(offset, len(all)-extensionLogLimit)
		got := make([]byte, len(all)-offset)
		if _, err := io.ReadFull(&reader, got); err != nil || !bytes.Equal(got, all[offset:]) {
			t.Fatalf("following reader changed after %d bytes: %v", len(all), err)
		}
	}
	bulk := bytes.Repeat([]byte("bulk"), 2048)
	logs.collect(iotest.DataErrReader(bytes.NewReader(bulk)))
	all = append(all, bulk...)
	late := extensionLogReader{logs: &logs}
	got, err := io.ReadAll(&late)
	if err != nil || !bytes.Equal(got, all[len(all)-extensionLogLimit:]) {
		t.Fatalf("late subscriber lost the log tail: %v", err)
	}
}

func TestExtensionViewReleasesFragmentedInput(t *testing.T) {
	r := extensionRuntime{writer: peb.Writer{Target: io.Discard}, sessions: make(map[uint32]*extensionPipe)}
	view, _, err := r.open()
	if err != nil {
		t.Fatal(err)
	}
	var wire bytes.Buffer
	writer := peb.Writer{Target: &wire}
	if err := writer.Write(peb.EditorRequest, 1, make([]byte, 512<<10)); err != nil {
		t.Fatal(err)
	}
	for chunk := range slices.Chunk(wire.Bytes(), 128<<10) {
		if _, err := view.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if cap(view.input) != 0 {
		t.Fatalf("completed request retained %d bytes of input", cap(view.input))
	}
}

func TestExtensionBufferWrapAndOverflow(t *testing.T) {
	var buffer extensionBuffer
	buffer.ready.L = &buffer.mu
	input := bytes.Repeat([]byte("0123456789"), 600)
	if _, err := buffer.Write(input); err != nil {
		t.Fatal(err)
	}
	first := make([]byte, 5000)
	_, _ = io.ReadFull(&buffer, first)
	if !bytes.Equal(first, input[:len(first)]) {
		t.Fatal("initial bytes changed")
	}
	_, _ = buffer.Write(input[:4000])
	rest := make([]byte, 5000)
	_, _ = io.ReadFull(&buffer, rest)
	if !bytes.Equal(rest, append(bytes.Clone(input[5000:]), input[:4000]...)) {
		t.Fatal("wrapped bytes changed")
	}
	if _, err := buffer.Write(make([]byte, extensionBacklog+1)); err != io.ErrShortBuffer {
		t.Fatal("unbounded backlog", err)
	}
	buffer.finish(io.EOF)
	if _, err := buffer.Read(rest); err != io.EOF {
		t.Fatal(err)
	}
}

func TestIdleExtensionViewsReleaseBurstStorage(t *testing.T) {
	serverEnd, extensionEnd := net.Pipe()
	r := newExtensionRuntime(serverEnd, io.NopCloser(bytes.NewReader(nil)), io.Discard)
	defer r.Close()
	defer extensionEnd.Close()
	var views [8]*extensionPipe
	for i := range views {
		view, _, err := r.open()
		if err != nil {
			t.Fatal(err)
		}
		views[i] = view
	}
	payload := bytes.Repeat([]byte("view"), 128<<10)
	wire := make([]byte, peb.HeaderSize+len(payload))
	writer := peb.Writer{Target: extensionEnd}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for _, view := range views {
		if err := writer.WriteSession(view.id, peb.UIUpdate, 0, payload); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(view, wire); err != nil || !bytes.Equal(wire[peb.HeaderSize:], payload) {
			t.Fatal("view frame changed", err)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	used := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("8 idle views after a 512 KiB message each retain %.3f MiB above baseline", float64(used)/(1<<20))
	if used > 384<<10 {
		t.Fatalf("idle views retained %d bytes of burst storage", used)
	}
	runtime.KeepAlive(views)
	runtime.KeepAlive(payload)
	runtime.KeepAlive(wire)
}

func TestExtensionSessionDoesNotConsumeProcessSlots(t *testing.T) {
	s := services{streams: map[uint64]*serviceStream{
		1: {process: &extensionPipe{}},
		2: {process: readOnlyStream{ReadCloser: &extensionLogReader{}}},
		3: {process: readOnlyStream{ReadCloser: io.NopCloser(bytes.NewReader(nil))}},
	}}
	if got := s.processSlots(); got != 1 {
		t.Fatalf("physical process slots = %d", got)
	}
}
