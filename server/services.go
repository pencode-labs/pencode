package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/pencode-labs/pencode/configuration"
	"github.com/pencode-labs/pencode/server/workspace"

	"github.com/onix-engine/onix/syntax"
	"github.com/pencode-labs/pencode/protocol"
)

type services struct {
	ctx                    context.Context
	watches                map[string]*workspaceWatch
	rebasePaths            map[string]gitRebasePaths
	roots                  map[string]bool
	projects               map[uint64]string
	derived                map[string]string
	snapshots              map[string]string
	streams                map[uint64]*serviceStream
	indexes                map[uint64]*serviceIndex
	syntax                 map[uint64]*syntaxSession
	history                *workspace.FileHistory
	extensions             *extensionService
	configurationDirectory string
	background             sync.WaitGroup
	next                   uint64
	mu                     sync.Mutex
	syntaxMu               sync.Mutex
}

func newServices(ctx context.Context, options Options) *services {
	s := &services{ctx: ctx, roots: make(map[string]bool), projects: make(map[uint64]string), derived: make(map[string]string), streams: make(map[uint64]*serviceStream), indexes: make(map[uint64]*serviceIndex), syntax: make(map[uint64]*syntaxSession)}
	s.extensions = &extensionService{owner: s, directory: options.ExtensionDirectory, entries: make(map[uint64]*extensionEntry)}
	s.extensions.stderr.ready.L = &s.extensions.stderr.mu
	s.watches = make(map[string]*workspaceWatch)
	s.configurationDirectory = options.ConfigurationDirectory
	if directory, err := s.toolConfigurationDirectory(); err == nil {
		s.history = &workspace.FileHistory{SettingsPath: filepath.Join(directory, "settings.json")}
	}
	return s
}
func (s *services) close() {
	s.extensions.close()
	s.mu.Lock()
	for _, watch := range s.watches {
		watch.cancel()
	}
	for _, p := range s.streams {
		p.close()
	}
	for _, p := range s.indexes {
		p.cancel()
	}
	snapshots := s.snapshots
	s.snapshots = nil
	s.mu.Unlock()
	s.background.Wait()
	for directory := range snapshots {
		_ = os.RemoveAll(directory)
	}
	s.syntaxMu.Lock()
	for _, p := range s.syntax {
		p.document.Close()
	}
	clear(s.syntax)
	syntax.ReleaseGrammarCache()
	s.syntaxMu.Unlock()
}
func (s *services) root(name string) error {
	s.mu.Lock()
	allowed := s.roots[name]
	s.mu.Unlock()
	if !allowed {
		return &protocol.Error{Code: protocol.NotFound, Message: "workspace is closed"}
	}
	return nil
}
func (s *services) dispatch(ctx context.Context, payload []byte, reply *serviceReply) error {
	d := protocol.Decoder{Buffer: payload}
	op := protocol.Operation(d.U32())
	root := d.String()
	if d.Err != nil {
		return d.Err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if root != "" {
		if err := s.root(root); err != nil {
			return err
		}
	}
	switch op {
	case protocol.DiskStorage:
		clean := protocol.StorageMask(d.U32())
		if root != "" || d.Done() != nil || clean & ^protocol.CleanableStorage != 0 {
			return protocol.ErrProtocol
		}
		config, err := s.toolConfigurationDirectory()
		if err != nil {
			return err
		}
		s.extensions.mu.Lock()
		extensions := s.extensions.directory
		s.extensions.mu.Unlock()
		report, err := workspace.DiskStorage(ctx, config, extensions, clean)
		if err != nil {
			return err
		}
		e := reply.encoder()
		e.String(report.Host)
		e.String(report.Problem)
		e.U64(report.Removed.Bytes)
		e.U64(report.Removed.Files)
		for _, item := range report.Sizes {
			e.U64(item.Bytes)
			e.U64(item.Files)
		}
		return nil
	case protocol.LanguageTools:
		if root != "" {
			return protocol.ErrProtocol
		}
		return s.languageTools(ctx, &d, reply.encoder())
	case protocol.PortList, protocol.PortConnect:
		if root != "" {
			return protocol.ErrProtocol
		}
		return s.port(ctx, op, &d, reply.encoder())
	case protocol.ConfigurationRead, protocol.SettingsSave:
		if root != "" {
			return protocol.ErrProtocol
		}
		directory, err := s.toolConfigurationDirectory()
		if err != nil {
			return err
		}
		if op == protocol.SettingsSave {
			data := d.Bytes()
			if err := d.Done(); err != nil {
				return err
			}
			return configuration.Save(ctx, directory, data)
		}
		if err := d.Done(); err != nil {
			return err
		}
		snapshot, err := configuration.Read(ctx, directory)
		if err != nil {
			return err
		}
		e := reply.encoder()
		e.String(directory)
		e.U32(uint32(len(snapshot.Files)))
		names := make([]string, 0, len(snapshot.Files))
		for name := range snapshot.Files {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			data := snapshot.Files[name]
			e.String(name)
			e.Bytes(data)
		}
		return nil
	case protocol.DirectoryBrowse:
		directory := d.String()
		if err := d.Done(); err != nil {
			return err
		}
		return browseDirectory(ctx, directory, reply.encoder())
	case protocol.GitCommand, protocol.GitSnapshotOpen, protocol.GitSnapshotClose, protocol.GitRepositories, protocol.GitCheckIgnore, protocol.GitRebasing, protocol.FileRead, protocol.FileSave, protocol.FileHistoryList, protocol.FileHistoryRestore, protocol.FileHistoryRead, protocol.ProcessOpen, protocol.TerminalOpen, protocol.IndexOpen, protocol.TextSearch, protocol.WorkspaceWatch:
		if root == "" {
			return protocol.ErrProtocol
		}
	}
	switch op {
	case protocol.WorkspaceWatch:
		after := d.U64()
		if err := d.Done(); err != nil {
			return err
		}
		return s.watchWorkspace(ctx, root, after, reply)
	case protocol.DebugAdapterOpen:
		return s.openDebugAdapter(ctx, root, &d, reply.encoder())
	case protocol.DebugTerminalOpen:
		return s.openDebugTerminal(ctx, root, &d, reply.encoder())
	case protocol.TextSearch:
		return s.searchText(ctx, root, &d, reply.encoder())
	case protocol.GitSnapshotOpen:
		revision := d.String()
		if d.Done() != nil {
			return protocol.ErrProtocol
		}
		return s.openGitSnapshot(ctx, root, revision, reply.encoder())
	case protocol.GitSnapshotClose:
		if d.Done() != nil {
			return protocol.ErrProtocol
		}
		s.mu.Lock()
		if _, ok := s.snapshots[root]; !ok {
			s.mu.Unlock()
			return protocol.ErrProtocol
		}
		delete(s.snapshots, root)
		delete(s.roots, root)
		s.mu.Unlock()
		return os.RemoveAll(root)
	case protocol.GitCommand:
		return s.git(ctx, root, &d, reply.encoder())
	case protocol.GitBlame:
		return gitBlame(ctx, root, &d, reply.encoder())
	case protocol.GitRepositories:
		return s.gitRepositories(ctx, root, &d, reply.encoder())
	case protocol.GitCheckIgnore:
		return s.gitCheckIgnore(ctx, root, &d, reply.encoder())
	case protocol.GitRebasing:
		if err := d.Done(); err != nil {
			return err
		}
		return s.gitRebasing(ctx, root, reply.encoder())
	case protocol.FileHistoryList, protocol.FileHistoryRestore, protocol.FileHistoryRead:
		return s.fileHistory(ctx, op, root, &d, reply.encoder())
	case protocol.FileRead, protocol.FileSave:
		return s.file(op, root, &d, reply.encoder())
	case protocol.DiffPatch:
		return s.diff(ctx, &d, reply.encoder())
	case protocol.ProcessOpen, protocol.TerminalOpen, protocol.StreamRead, protocol.StreamWrite, protocol.StreamResize, protocol.StreamClose, protocol.StreamWait, protocol.StreamCloseWrite:
		return s.process(ctx, op, root, &d, reply)
	case protocol.IndexOpen, protocol.IndexNext, protocol.IndexClose, protocol.IndexDelta, protocol.PathSearch:
		return s.index(ctx, op, root, &d, reply.encoder())
	case protocol.SyntaxAnalyze, protocol.SyntaxRelease:
		return s.analyze(ctx, op, &d, reply.encoder())
	case protocol.ExtensionStderr, protocol.ExtensionList, protocol.ExtensionLoad, protocol.ExtensionResource, protocol.ExtensionResources, protocol.ExtensionProcess, protocol.ExtensionLanguageProcess, protocol.ExtensionBegin, protocol.ExtensionWrite, protocol.ExtensionPrepare, protocol.ExtensionCommit, protocol.ExtensionAbort, protocol.ExtensionEnable, protocol.ExtensionRemove:
		return s.extensions.dispatch(ctx, op, root, &d, reply.encoder())
	default:
		return protocol.ErrProtocol
	}
}

// Closing a workspace revokes its derived repository roots and process handles.
func (s *services) closeWorkspace(id uint64) {
	// Match extension process creation's lock order so a reopened root cannot
	// acquire a runtime that belongs to the workspace being closed.
	s.extensions.mu.Lock()
	defer s.extensions.mu.Unlock()
	s.mu.Lock()
	root := s.projects[id]
	delete(s.projects, id)
	delete(s.roots, root)
	delete(s.rebasePaths, root)
	if watch := s.watches[root]; watch != nil {
		watch.cancel()
		delete(s.watches, root)
	}
	for derived, owner := range s.derived {
		if owner == root {
			replacement := ""
			for _, opened := range s.projects {
				relative, err := filepath.Rel(derived, opened)
				inside, insideErr := filepath.Rel(opened, derived)
				if err == nil && filepath.IsLocal(relative) || insideErr == nil && filepath.IsLocal(inside) {
					replacement = opened
					break
				}
			}
			if replacement != "" {
				s.derived[derived] = replacement
			} else {
				delete(s.roots, derived)
				delete(s.rebasePaths, derived)
				delete(s.derived, derived)
			}
		}
	}
	for _, opened := range s.projects {
		s.roots[opened] = true
	}
	for directory, owner := range s.snapshots {
		if !s.roots[owner] {
			delete(s.snapshots, directory)
			delete(s.roots, directory)
			s.background.Add(1)
			go func() { defer s.background.Done(); _ = os.RemoveAll(directory) }()
		}
	}
	for key, p := range s.indexes {
		if p.root == root {
			p.cancel()
			delete(s.indexes, key)
		}
	}
	for key, p := range s.streams {
		if p.root != "" && !s.roots[p.root] {
			delete(s.streams, key)
			s.background.Add(1)
			go func() { defer s.background.Done(); p.close() }()
		}
	}
	if root != "" && !s.roots[root] {
		for _, entry := range s.extensions.entries {
			if runtime := entry.runtimes[root]; runtime != nil {
				delete(entry.runtimes, root)
				runtime.Close()
			}
		}
	}
	s.mu.Unlock()
}
