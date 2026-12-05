package extensions

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/pencode-labs/pencode/peb"
)

type EditorResult struct {
	Reply   peb.EditorReply
	Err     error
	Assets  map[string][]byte
	Message peb.EditorMessage
}

// EditorSession owns one view in the window's shared extension process.
// All pipe I/O happens on its worker; the UI submits at most one outstanding request and never blocks.
type EditorSession struct {
	Results  <-chan EditorResult
	Done     <-chan struct{}
	settings chan peb.SettingValues
	requests chan peb.EditorMessage
	cancel   context.CancelFunc
	files    fileChangeMailbox
}

func (editor *Editor) Start(root string, values peb.SettingValues, wake func()) *EditorSession {
	ctx, cancel := context.WithCancel(context.Background())
	results, done := make(chan EditorResult, 1), make(chan struct{})
	s := &EditorSession{Results: results, Done: done, settings: make(chan peb.SettingValues, 1), requests: make(chan peb.EditorMessage, 1), cancel: cancel}
	s.files.initialize()
	go func() {
		defer s.files.stop()
		defer close(done)
		defer close(results)
		defer cancel()
		publish := func(r EditorResult) {
			select {
			case results <- r:
				if wake != nil {
					wake()
				}
			case <-ctx.Done():
			}
		}
		if err := editor.run(ctx, root, values, s.settings, s.requests, &s.files, publish); err != nil && ctx.Err() == nil {
			publish(EditorResult{Err: err})
		}
	}()
	return s
}

func (s *EditorSession) SubmitSettings(values peb.SettingValues) bool {
	return submitSettings(s.settings, s.Done, values)
}

func (s *EditorSession) Submit(message peb.EditorMessage) bool {
	select {
	case <-s.Done:
		return false
	default:
	}
	select {
	case s.requests <- message:
		return true
	default:
		return false
	}
}

// Close releases this view asynchronously; the window's extension process stays alive.
func (s *EditorSession) Close() {
	if s != nil {
		s.cancel()
	}
}

func (editor *Editor) run(parent context.Context, root string, values peb.SettingValues, settings <-chan peb.SettingValues, requests <-chan peb.EditorMessage, fileEvents *fileChangeMailbox, publish func(EditorResult)) (err error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stream, stderr, closeProcess, err := openExtensionProcess(ctx, editor.remote, root, editor.Output)
	if err != nil {
		return err
	}
	// Continuously receive EOF so idle views also observe a shared-process crash.
	input, received := io.Pipe()
	readerDone := make(chan struct{})
	var readerErr error
	go func() {
		defer close(readerDone)
		_, readerErr = io.Copy(received, stream)
		_ = received.CloseWithError(readerErr)
		if readerErr == nil {
			readerErr = io.EOF
		}
	}()
	defer func() {
		cancel()
		_ = input.Close()
		closeProcess()
		<-readerDone
		if err != nil && stderr.used > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(stderr.data[:stderr.used])))
		}
	}()
	r, w := peb.Reader{Source: input}, peb.Writer{Target: stream}
	// Each exchange is bounded, but an idle extension has no deadline.
	deadline := time.AfterFunc(StartupTimeout, cancel)
	defer deadline.Stop()
	data, _ := peb.EncodeHello(nil, peb.Hello{Host: "pencode", Capabilities: peb.Capabilities})
	if err = w.Write(peb.Initialize, 1, data); err != nil {
		return err
	}
	f, err := r.Read()
	if err != nil {
		return err
	}
	if f.Kind != peb.Register || f.ID != 1 {
		return peb.ErrProtocol
	}
	c, err := peb.DecodeContributions(f.Payload)
	if err != nil {
		return err
	}
	found := c.ActionService
	for _, candidate := range c.Actions {
		if candidate.ID == editor.LocalID && candidate.Location.IsEditor() {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("editor %s is no longer registered", editor.ID)
	}
	values = peb.ResolveSettings(c.Settings, values)
	data, err = exchangeSettings(&r, &w, data, values, 2)
	if err != nil {
		return err
	}
	deadline.Stop()
	resources := editor.documentResources(root)
	id := uint32(2)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-readerDone:
			return readerErr
		case values := <-settings:
			id++
			if id == 0 {
				id++
			}
			deadline.Reset(StartupTimeout)
			data, err = exchangeSettings(&r, &w, data, values, id)
			deadline.Stop()
			if err != nil {
				return err
			}
		case <-fileEvents.ready:
			changes := fileEvents.take()
			if changes.Root == "" {
				continue
			}
			id++
			if id == 0 {
				id++
			}
			deadline.Reset(StartupTimeout)
			data, err = peb.EncodeFileChanges(data, changes)
			if err != nil {
				return err
			}
			if err = w.Write(peb.FileChangesRequest, id, data); err != nil {
				return err
			}
			f, err = r.Read()
			deadline.Stop()
			if err != nil {
				return err
			}
			if f.ID != id {
				return peb.ErrProtocol
			}
			if f.Kind == peb.Failure {
				message, decodeErr := peb.DecodeFailure(f.Payload)
				if decodeErr != nil {
					return decodeErr
				}
				return errors.New(message)
			}
			if f.Kind != peb.FileChangesResponse {
				return peb.ErrProtocol
			}
		case message := <-requests:
			id++
			if id == 0 {
				id++
			}
			timeout := StartupTimeout
			if editor.Location == peb.CompareWith && message.Event.Kind != "grid" {
				// Opening or switching a sheet can compare two complete documents.
				timeout = time.Minute
			}
			deadline.Reset(timeout)
			data, err = peb.EncodeEditorMessage(data, message)
			if err != nil {
				return err
			}
			if err = w.Write(peb.EditorRequest, id, data); err != nil {
				return err
			}
			f, err = r.Read()
			if err != nil {
				return err
			}
			deadline.Stop()
			if f.ID != id {
				return peb.ErrProtocol
			}
			if f.Kind == peb.Failure {
				message, decodeErr := peb.DecodeFailure(f.Payload)
				if decodeErr != nil {
					return decodeErr
				}
				return errors.New(message)
			}
			if f.Kind != peb.EditorResponse {
				return peb.ErrProtocol
			}
			reply, decodeErr := peb.DecodeEditorReply(f.Payload)
			if decodeErr != nil {
				return decodeErr
			}
			resourceCtx, finishResources := context.WithTimeout(ctx, StartupTimeout)
			resources.document = message.Path
			assets, prepareErr := resources.prepare(resourceCtx, reply.View, "")
			finishResources()
			if prepareErr != nil {
				return prepareErr
			}
			publish(EditorResult{Message: message, Reply: reply, Assets: assets})
		}
	}
}
