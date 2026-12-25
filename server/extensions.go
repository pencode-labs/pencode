package server

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/pencode-labs/pencode/peb"
	"github.com/pencode-labs/pencode/protocol"
	"github.com/pencode-labs/pencode/server/extensionhost"
	"github.com/pencode-labs/pencode/transport"
)

const (
	extensionCacheBytes        = 128 << 20
	extensionResourcePageBytes = 16 << 20
)

type extensionEntry struct {
	runtimes     map[string]*extensionRuntime
	ctx          context.Context
	root         *os.Root
	cancel       context.CancelFunc
	upload       *extensionhost.Upload
	resourceData map[string][]byte
	registration extensionhost.Registration
	resourceSize int
	uploadMu     sync.Mutex
	committed    bool
	enable       bool
}

type extensionService struct {
	owner         *services
	entries       map[uint64]*extensionEntry
	directory     string
	stderr        extensionStderr
	next          uint64
	resourceBytes int
	mu            sync.Mutex
	closed        bool
}

func (s *extensionService) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for id, entry := range s.entries {
		s.remove(id, entry)
	}
}

func (s *extensionService) remove(id uint64, entry *extensionEntry) {
	delete(s.entries, id)
	if entry.cancel != nil {
		entry.cancel()
	}
	s.stopProcesses(id, entry)
	s.resourceBytes -= entry.resourceSize
	if entry.root != nil {
		entry.root.Close()
	}
	if entry.upload != nil {
		entry.uploadMu.Lock()
		entry.upload.Close()
		entry.uploadMu.Unlock()
	}
}

func (s *extensionService) stopProcesses(id uint64, entry *extensionEntry) {
	for _, runtime := range entry.runtimes {
		runtime.Close()
	}
	clear(entry.runtimes)
	s.owner.mu.Lock()
	var closing []*serviceStream
	for key, stream := range s.owner.streams {
		if stream.extension == id {
			delete(s.owner.streams, key)
			closing = append(closing, stream)
		}
	}
	s.owner.mu.Unlock()
	for _, stream := range closing {
		stream.close()
	}
}

func (s *extensionService) revoke(name string, except uint64) {
	for id, entry := range s.entries {
		if id != except && entry.registration.Info.ID == name {
			s.remove(id, entry)
		}
	}
}

func (s *extensionService) pending() int {
	n := 0
	for _, entry := range s.entries {
		if !entry.committed {
			n++
		}
	}
	return n
}

func (s *extensionService) encode(id uint64, entry *extensionEntry, e *protocol.Encoder) error {
	data, err := peb.EncodeContributions(nil, entry.registration.Contributions)
	if err != nil {
		return err
	}
	e.U64(id)
	protocol.EncodeExtension(e, entry.registration.Info)
	e.Bytes(data)
	e.String(entry.registration.Diagnostics)
	return nil
}

func (s *extensionService) register(ctx context.Context, directory, id string, enable bool) (*extensionEntry, error) {
	r, err := extensionhost.Register(ctx, directory, id, enable, s.stderr.writer(id))
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := extensionhost.OpenPackage(directory)
	if err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancel(s.owner.ctx)
	return &extensionEntry{registration: r, root: root, ctx: lifetime, cancel: cancel, enable: enable, resourceData: make(map[string][]byte)}, nil
}

func (s *extensionService) dispatch(ctx context.Context, op protocol.Operation, root string, d *protocol.Decoder, e *protocol.Encoder) error {
	// Extension metadata and installation mutations share one owner. Stream I/O
	// uses the independent stream scheduler and never holds this lock.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return context.Canceled
	}
	if op == protocol.ExtensionStderr {
		if root != "" || d.Done() != nil {
			return protocol.ErrProtocol
		}
		s.owner.mu.Lock()
		defer s.owner.mu.Unlock()
		if len(s.owner.streams) >= 2*peb.MaxSessions+16 {
			return &protocol.Error{Code: protocol.Busy, Message: "stream budget exceeded"}
		}
		reader := &extensionLogReader{logs: &s.stderr.extensionLogs}
		s.owner.attachProcess(readOnlyStream{reader}, nil, "", 0, e)
		return nil
	}
	if s.directory == "" {
		var err error
		s.directory, err = extensionhost.Directory()
		if err != nil {
			return err
		}
	}
	var err error
	s.directory, err = filepath.Abs(s.directory)
	if err != nil {
		return err
	}
	switch op {
	case protocol.ExtensionList:
		if err := d.Done(); err != nil {
			return err
		}
		items, err := extensionhost.List(s.directory)
		if err != nil {
			return err
		}
		e.String(s.directory)
		e.String(runtime.GOOS)
		e.String(runtime.GOARCH)
		if len(items) > extensionhost.MaxExtensions {
			return &protocol.Error{Code: protocol.Busy, Message: "extension limit exceeded"}
		}
		e.U32(uint32(len(items)))
		enabled := make(map[string]bool, len(items))
		for _, item := range items {
			enabled[item.ID] = !item.Disabled && item.Problem == ""
			protocol.EncodeExtension(e, item)
		}
		for id, entry := range s.entries {
			if entry.committed && !enabled[entry.registration.Info.ID] {
				s.remove(id, entry)
			}
		}
		return nil
	case protocol.ExtensionLoad, protocol.ExtensionEnable, protocol.ExtensionRemove:
		name := d.String()
		enabled := false
		if op == protocol.ExtensionEnable {
			v := d.U32()
			if v > 1 {
				return protocol.ErrProtocol
			}
			enabled = v == 1
		}
		if err := d.Done(); err != nil {
			return err
		}
		if !extensionhost.ValidID(name) {
			return protocol.ErrProtocol
		}
		directory := filepath.Join(s.directory, name)
		if op == protocol.ExtensionRemove {
			if _, err := os.Lstat(directory); err != nil {
				return err
			}
			s.revoke(name, 0)
			return os.RemoveAll(directory)
		}
		if op == protocol.ExtensionEnable && !enabled {
			item, err := extensionhost.SetDisabled(ctx, s.directory, name, true)
			if err != nil {
				return err
			}
			s.revoke(name, 0)
			protocol.EncodeExtension(e, item)
			return nil
		}
		info, err := extensionhost.Inspect(s.directory, name)
		if err != nil {
			return err
		}
		if info.Disabled && !enabled {
			s.revoke(name, 0)
			return s.encode(0, &extensionEntry{registration: extensionhost.Registration{Info: info}}, e)
		}
		for id, entry := range s.entries {
			if entry.committed && !info.Disabled && entry.registration.Info.ID == name {
				return s.encode(id, entry, e)
			}
		}
		for id, entry := range s.entries {
			if !entry.committed && entry.enable && entry.registration.Info.ID == name {
				s.remove(id, entry)
			}
		}
		if len(s.entries) >= extensionhost.MaxExtensions+protocol.MaxExtensionTransactions || enabled && s.pending() >= protocol.MaxExtensionTransactions {
			return &protocol.Error{Code: protocol.Busy, Message: "extension registration budget exceeded"}
		}
		entry, err := s.register(ctx, directory, name, enabled)
		if err != nil {
			return err
		}
		s.next++
		id := s.next
		entry.committed = !enabled
		s.entries[id] = entry
		return s.encode(id, entry, e)
	case protocol.ExtensionBegin:
		replace := d.String()
		if err := d.Done(); err != nil {
			return err
		}
		if s.pending() >= protocol.MaxExtensionTransactions || len(s.entries) >= extensionhost.MaxExtensions+protocol.MaxExtensionTransactions {
			return &protocol.Error{Code: protocol.Busy, Message: "at most two extension transactions may be pending"}
		}
		upload, err := extensionhost.Begin(s.directory, replace)
		if err != nil {
			return err
		}
		s.next++
		lifetime, cancel := context.WithCancel(s.owner.ctx)
		s.entries[s.next] = &extensionEntry{upload: upload, ctx: lifetime, cancel: cancel}
		e.U64(s.next)
		return nil
	}

	id := d.U64()
	entry := s.entries[id]
	if d.Err != nil {
		return d.Err
	}
	if entry == nil {
		return &protocol.Error{Code: protocol.NotFound, Message: "extension handle is closed"}
	}
	switch op {
	case protocol.ExtensionWrite:
		name, offset, mode, final, data := d.String(), d.U64(), d.U32(), d.U32(), d.Bytes()
		if err := d.Done(); err != nil {
			return err
		}
		if entry.upload == nil || entry.root != nil || final > 1 || len(data) > protocol.ChunkSize {
			return protocol.ErrProtocol
		}
		return s.withUpload(id, entry, func(upload *extensionhost.Upload) error {
			return upload.Write(name, offset, mode, final == 1, data)
		})
	case protocol.ExtensionPrepare:
		if err := d.Done(); err != nil {
			return err
		}
		if entry.upload == nil || entry.root != nil {
			return protocol.ErrProtocol
		}
		var r extensionhost.Registration
		err := s.withUpload(id, entry, func(upload *extensionhost.Upload) error {
			prepareCtx, cancel := context.WithCancel(ctx)
			stop := context.AfterFunc(entry.ctx, cancel)
			defer stop()
			defer cancel()
			var err error
			r, err = upload.Prepare(prepareCtx, s.stderr.writer)
			return err
		})
		if err != nil {
			return err
		}
		entry.registration = r
		entry.root, err = extensionhost.OpenPackage(r.Info.Path)
		entry.resourceData = make(map[string][]byte)
		if err != nil {
			return err
		}
		return s.encode(id, entry, e)
	case protocol.ExtensionResource:
		name, limit := d.String(), int64(d.U32())
		if err := d.Done(); err != nil {
			return err
		}
		if entry.root == nil || !extensionhost.ValidResourcePath(name, true) || limit < 1 || limit > extensionhost.MaxFileBytes {
			return protocol.ErrProtocol
		}
		data, err := s.readResource(entry, name, limit)
		if err != nil {
			return err
		}
		e.Bytes(data)
		return nil
	case protocol.ExtensionResources:
		limit, count := int64(d.U32()), d.U32()
		if limit < 1 || limit > extensionhost.MaxFileBytes || count > extensionhost.MaxPackageFiles || count > uint32(len(d.Buffer)/4) {
			return protocol.ErrProtocol
		}
		names := make([]string, count)
		seen := make(map[string]bool, len(names))
		for i := range names {
			names[i] = d.String()
			if !extensionhost.ValidResourcePath(names[i], true) || seen[names[i]] {
				return protocol.ErrProtocol
			}
			seen[names[i]] = true
		}
		if err := d.Done(); err != nil {
			return err
		}
		if entry.root == nil {
			return protocol.ErrProtocol
		}
		countOffset := len(e.Buffer)
		e.U32(0)
		returned := uint32(0)
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			data, err := s.readResource(entry, name, limit)
			if err != nil {
				return err
			}
			if returned > 0 && len(e.Buffer)+len(name)+len(data)+8 > extensionResourcePageBytes {
				break
			}
			e.String(name)
			e.Bytes(data)
			returned++
		}
		binary.LittleEndian.PutUint32(e.Buffer[countOffset:], returned)
		return nil
	case protocol.ExtensionCommit:
		if err := d.Done(); err != nil {
			return err
		}
		if entry.root == nil {
			return protocol.ErrProtocol
		}
		if !entry.committed {
			if entry.upload != nil {
				name := entry.registration.Info.ID
				target, err := entry.upload.Publish(s.directory, name, func() {
					for oldID, old := range s.entries {
						if old.committed && old.registration.Info.ID == name {
							s.stopProcesses(oldID, old)
						}
					}
				})
				if err != nil {
					return err
				}
				entry.registration.Info.Path = target
			} else if entry.enable {
				item, err := extensionhost.SetDisabled(ctx, s.directory, entry.registration.Info.ID, false)
				if err != nil {
					return err
				}
				entry.registration.Info = item
			}
			entry.committed = true
			s.revoke(entry.registration.Info.ID, id)
			if entry.upload != nil {
				entry.upload.Close()
				entry.upload = nil
			}
		}
		protocol.EncodeExtension(e, entry.registration.Info)
		return nil
	case protocol.ExtensionAbort:
		if err := d.Done(); err != nil {
			return err
		}
		if entry.committed {
			return protocol.ErrProtocol
		}
		s.remove(id, entry)
		return nil
	case protocol.ExtensionProcess, protocol.ExtensionLanguageProcess:
		language := ""
		var values peb.SettingValues
		if op == protocol.ExtensionLanguageProcess {
			language = d.String()
			var err error
			values, err = peb.DecodeSettingValues(d.Bytes())
			if err != nil {
				return err
			}
		}
		if err := d.Done(); err != nil {
			return err
		}
		if !entry.committed || entry.registration.Info.Disabled || entry.root == nil || op == protocol.ExtensionLanguageProcess && root == "" {
			return fmt.Errorf("extension is not active")
		}
		return s.openProcess(ctx, id, entry, root, language, values, e)
	}
	return protocol.ErrProtocol
}

// Serialize writes and probes on this staging directory. Releasing its lock
// before retaking the registry lock lets an abort cancel and clean up the upload.
func (s *extensionService) withUpload(id uint64, entry *extensionEntry, run func(*extensionhost.Upload) error) error {
	if !entry.uploadMu.TryLock() {
		return &protocol.Error{Code: protocol.Busy, Message: "extension upload is in use"}
	}
	upload := entry.upload
	s.mu.Unlock()
	err := run(upload)
	entry.uploadMu.Unlock()
	s.mu.Lock()
	if s.entries[id] != entry {
		return context.Canceled
	}
	return err
}

func (s *extensionService) readResource(entry *extensionEntry, name string, limit int64) ([]byte, error) {
	if data, ok := entry.resourceData[name]; ok {
		if int64(len(data)) > limit {
			return nil, fmt.Errorf("oversized extension resource %q", name)
		}
		return data, nil
	}
	limit = min(limit, int64(extensionhost.MaxResourceBytes-entry.resourceSize), int64(extensionCacheBytes-s.resourceBytes))
	data, err := extensionhost.ReadResource(entry.root, name, limit)
	if err != nil {
		return nil, err
	}
	if entry.resourceSize+len(data) > extensionhost.MaxResourceBytes || len(entry.resourceData) >= extensionhost.MaxPackageFiles || s.resourceBytes+len(data) > extensionCacheBytes {
		return nil, &protocol.Error{Code: protocol.Busy, Message: "extension resource budget exceeded"}
	}
	entry.resourceSize += len(data)
	s.resourceBytes += len(data)
	entry.resourceData[name] = data
	return data, nil
}

func (s *extensionService) openProcess(ctx context.Context, id uint64, entry *extensionEntry, root, language string, values peb.SettingValues, e *protocol.Encoder) error {
	s.owner.mu.Lock()
	defer s.owner.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if root != "" && !s.owner.roots[root] {
		return &protocol.Error{Code: protocol.NotFound, Message: "workspace is closed"}
	}
	if len(s.owner.streams)+2 > 2*peb.MaxSessions+16 {
		return &protocol.Error{Code: protocol.Busy, Message: "stream budget exceeded"}
	}
	if language == "" {
		runtime := entry.runtimes[root]
		if runtime != nil && !runtime.alive() {
			runtime.Close()
			runtime = nil
		}
		if runtime == nil {
			logs, childLogs, err := os.Pipe()
			if err != nil {
				return err
			}
			p, err := extensionhost.Open(entry.root, entry.registration.Info.Path, entry.registration.Info.ExtensionManifest, childLogs)
			childLogs.Close()
			if err != nil {
				logs.Close()
				return err
			}
			runtime = newExtensionRuntime(p, logs, s.stderr.writer(entry.registration.Info.ID))
			if entry.runtimes == nil {
				entry.runtimes = make(map[string]*extensionRuntime)
			}
			entry.runtimes[root] = runtime
		}
		p, logs, err := runtime.open()
		if err != nil {
			return err
		}
		s.owner.attachProcess(p, logs, root, id, e)
		return nil
	}
	if s.owner.processSlots()+2 > 16 {
		return &protocol.Error{Code: protocol.Busy, Message: "process budget exceeded"}
	}
	logs, childLogs, err := os.Pipe()
	if err != nil {
		return err
	}
	var p io.ReadWriteCloser
	err = fmt.Errorf("unknown extension language server %q", language)
	for _, server := range entry.registration.Contributions.LanguageServers {
		if server.ID != language {
			continue
		}
		command := server.Command
		if strings.ContainsAny(command, "/\\") && !filepath.IsAbs(command) {
			if !extensionhost.ValidResourcePath(filepath.ToSlash(command), false) {
				break
			}
			f, checkErr := entry.root.Open(command)
			if checkErr != nil {
				err = checkErr
				break
			}
			f.Close()
			command = filepath.Join(entry.registration.Info.Path, command)
		}
		args, settingsErr := server.LaunchArgs(entry.registration.Contributions.Settings, values)
		if settingsErr != nil {
			err = settingsErr
			break
		}
		p, err = transport.StartWithOutput(root, command, childLogs, args...)
		break
	}
	childLogs.Close()
	if err != nil {
		logs.Close()
		return err
	}
	s.owner.attachProcess(p, logs, root, id, e)
	return nil
}
