package protocol

import "strings"

// Service operations share the connection's cancellation and chunking rules.
type Operation uint32

const (
	GitCommand Operation = iota + 1
	FileRead
	FileSave
	DiffPatch
	ProcessOpen
	TerminalOpen
	StreamRead
	StreamWrite
	StreamResize
	StreamClose
	StreamWait
	IndexOpen
	IndexNext
	IndexClose
	PathSearch
	SyntaxAnalyze
	SyntaxRelease
	ExtensionList
	ExtensionLoad
	ExtensionResource
	ExtensionProcess
	ExtensionLanguageProcess
	ExtensionBegin
	ExtensionWrite
	ExtensionPrepare
	ExtensionCommit
	ExtensionAbort
	ExtensionEnable
	ExtensionRemove
	ExtensionResources
	DirectoryBrowse
	ConfigurationRead
	SettingsSave
	PortList
	PortConnect
	StreamCloseWrite
	GitRepositories
	TextSearch
	DebugAdapterOpen
	DebugTerminalOpen
	WorkspaceWatch
	GitCheckIgnore
	GitRebasing
	LanguageTools
	FileHistoryList
	FileHistoryRestore
	FileHistoryRead
	DiskStorage
	IndexDelta
	GitBlame
	ExtensionStderr
	GitSnapshotOpen
	GitSnapshotClose
)

type WorkspaceChange uint32

const (
	WorkspaceTreeChanged WorkspaceChange = 1 << iota
	WorkspaceGitChanged
	WorkspaceRepositoriesChanged
	WorkspaceIgnoreChanged
	WorkspaceGitRefsChanged
)

type Port struct {
	Host    string
	Process string
	PID     uint32
	Number  uint16
}

const (
	IndexPageSize   = 256
	IndexEntryLimit = 262144
	IndexDepthLimit = 256
)

// IndexEdit replaces Removed rows of the previous snapshot at Start with
// Inserted consecutive rows from the delta's entry payload.
type IndexEdit struct {
	Start, Removed, Inserted int
}

type IndexEntry struct {
	Path      string
	Depth     uint16
	Directory bool
}

func (e IndexEntry) Name() string { return e.Path[strings.LastIndexByte(e.Path, '/')+1:] }

// FileOperation is shared by every native watcher and file-service consumer.
type FileOperation uint8

const (
	FileCreated FileOperation = 1 << iota
	FileWritten
	FileRemoved
	FileRenamed
	FileMetadataChanged
)

type FileEvent struct {
	Path      string // Workspace-relative, slash-separated; never an external Git path.
	Op        FileOperation
	Directory bool
}
type FileChanges struct {
	Files   []FileEvent
	Version uint64
	Changes WorkspaceChange
	Reset   bool // Reconcile when history or native events overflowed.
}

const FileHistoryPageSize = 100
const FileComparisonLimit = 2 << 20

type FileVersion struct {
	Path string
	Time uint64 // Unix nanoseconds, unique within a file's history.
}
