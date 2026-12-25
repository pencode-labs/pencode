package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/text/piecetree"
	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/internal/languagetool"
	"github.com/pencode-labs/pencode/lsp"
	"github.com/pencode-labs/pencode/peb"
)

type pencodeLanguageKey struct {
	root, id string
	pane     int
}
type pencodeLanguageState struct {
	servers          []*extensions.LanguageServer
	sessions         map[pencodeLanguageKey]*pencodeLanguageSession
	documents        map[*openFile]*pencodeLanguageDocument
	events           chan pencodeLanguageEvent
	semanticDocument *pencodeLanguageDocument
	panel            pencodeLanguagePanel
}
type pencodeLanguageDocument struct {
	tab         *sourceTab
	file        *openFile
	project     *pencodeProject
	foldSession *pencodeLanguageSession
	semantic    *pencodeSemanticTokens
	servers     map[*pencodeLanguageSession]pencodeLanguageSynced
	diagnostics map[*pencodeLanguageSession][]lsp.Diagnostic
	content     piecetree.Snapshot
	saved       piecetree.Snapshot
	root        string
	uri         lsp.URI
	pane        int
	foldVersion int
	version     int
	foldPending bool
	seen        bool
}
type pencodeLanguageSynced struct {
	update       *pencodeLanguageUpdate
	version      int
	saveRevision uint64
}
type pencodeLanguageSession struct {
	server       *extensions.LanguageServer
	client       *lsp.Client // published on UI thread by ready event
	jobs         chan pencodeLanguageJob
	cancel       context.CancelFunc
	done         chan struct{}
	idleUntil    time.Time
	key          pencodeLanguageKey
	used, failed bool
}

// At most one queued snapshot per document is retained while a request runs.
// Updating it drops obsolete source strings rather than filling the job queue.
type pencodeLanguageUpdate struct {
	job   pencodeLanguageJob
	mu    sync.Mutex
	taken bool
}

func (u *pencodeLanguageUpdate) replace(job pencodeLanguageJob) bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.taken || job.save {
		return false
	}
	if u.job.save && !job.save {
		job.save = true
		job.saved = u.job.saved
	}
	u.job = job
	return true
}
func (u *pencodeLanguageUpdate) take() pencodeLanguageJob {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.taken = true
	job := u.job
	u.job = pencodeLanguageJob{}
	return job
}

type pencodeLanguageJob struct {
	params      any
	context     context.Context
	update      *pencodeLanguageUpdate
	document    *pencodeLanguageDocument
	saved       piecetree.Snapshot
	content     piecetree.Snapshot
	method      string
	uri         lsp.URI
	pane        int
	version     int
	offset      int
	token       uint64
	close, save bool
	notify      bool
	willSave    bool
	semantic    bool
	folding     bool
	hover       bool
	automatic   bool
}
type pencodeLanguageEvent struct {
	err     error
	session *pencodeLanguageSession
	client  *lsp.Client
	reply   chan pencodeLanguageReply
	method  string
	params  json.RawMessage
	result  json.RawMessage
	job     pencodeLanguageJob
}
type pencodeLanguageReply struct {
	result any
	err    error
}

func (model *workspaceModel) importLanguageServers(servers []extensions.LanguageServer) {
	if len(servers) == 0 {
		return
	}
	if model.languages == nil {
		model.languages = &pencodeLanguageState{sessions: make(map[pencodeLanguageKey]*pencodeLanguageSession), documents: make(map[*openFile]*pencodeLanguageDocument), events: make(chan pencodeLanguageEvent, 128)}
	}
	for i := range servers {

		model.languages.servers = append(model.languages.servers, &servers[i])
	}
}
func (model *workspaceModel) removeLanguageServers(prefix string) {
	state := model.languages
	if state == nil {
		return
	}
	kept := state.servers[:0]
	for _, server := range state.servers {
		if !strings.HasPrefix(server.ID, prefix) {
			kept = append(kept, server)
		}
	}
	clear(state.servers[len(kept):])
	state.servers = kept
	model.stopLanguageSessions(func(key pencodeLanguageKey, _ *extensions.LanguageServer) bool {
		return strings.HasPrefix(key.id, prefix)
	})
}

func (model *workspaceModel) refreshLanguageSettings(id string, previous, current peb.SettingValues) {
	if model.languages == nil {
		return
	}
	model.stopLanguageSessions(func(_ pencodeLanguageKey, server *extensions.LanguageServer) bool {
		if extensionOwner(server.ID) == id {
			for _, arg := range server.Args {
				if setting, ok := peb.LaunchSetting(arg); ok && !bytes.Equal(previous[setting], current[setting]) {
					return true
				}
			}
		}
		return false
	})
}

func (model *workspaceModel) stopLanguageSessions(match func(pencodeLanguageKey, *extensions.LanguageServer) bool) {
	state := model.languages
	stopped := false
	for key, session := range state.sessions {
		if !match(key, session.server) {
			continue
		}
		stopped = true
		session.cancel()
		delete(state.sessions, key)
		model.clearSessionProblems(session)
		for _, doc := range state.documents {
			delete(doc.servers, session)
			delete(doc.diagnostics, session)
			if doc.foldSession == session {
				doc.resetFoldProvider()
			}
			if doc.semantic != nil && doc.semantic.session == session {
				doc.semantic = nil
				model.semanticPaintRevision++
			}
		}
	}
	if !stopped {
		return
	}
	model.dismissLanguagePanel()
	model.cancelLanguageAutomatic()
	model.cancelLanguageHover()
	model.dismissLanguageContext()
	state.panel = pencodeLanguagePanel{}
}
func (model *workspaceModel) closeLanguageServers() {
	if model.builtinTools != nil && model.builtinTools.cancel != nil {
		model.builtinTools.cancel()
	}
	model.builtinTools = nil
	model.closeReferenceWorker()
	model.closeHoverWorker()
	model.cancelLanguageAutomatic()
	model.cancelLanguageHover()
	model.dismissLanguageContext()
	if state := model.languages; state != nil {
		model.dismissLanguagePanel()
		for _, doc := range state.documents {
			doc.resetFoldProvider()
		}
		for _, session := range state.sessions {
			session.cancel()
		}
		model.languages = nil
		clear(model.bottom.diagnostics)
		model.bottom.diagnosticRevision++
		model.bottom.problemsDirty = true
	}
}

// Snapshot settings on the foreground thread before starting a language process.
type languageLaunch struct {
	values peb.SettingValues
	server extensions.LanguageServer
}

func (model *workspaceModel) languageLaunch(server *extensions.LanguageServer) languageLaunch {
	var values peb.SettingValues
	for _, arg := range server.Args {
		if setting, ok := peb.LaunchSetting(arg); ok {
			if values == nil {
				values = make(peb.SettingValues)
			}
			if value := model.extensionSettingValues(extensionOwner(server.ID))[setting]; value != nil {
				values[setting] = value
			}
		}
	}
	return languageLaunch{values: values, server: *server}
}

func (l languageLaunch) start(startup context.Context, backend *client.Client, root string, handler lsp.Handler) (*lsp.Client, error) {
	scoped := &l.server
	if strings.HasPrefix(scoped.ID, "builtin/") {
		options, err := readProjectToolOptions(startup, backend, root, languageOptionsDir, scoped.LocalID)
		if err != nil {
			return nil, err
		}
		if len(options.Args) != 0 {
			scoped.Args = append(scoped.Args[:len(scoped.Args):len(scoped.Args)], options.Args...)
		}
		if options.InitializationOptions != nil {
			scoped.InitializationOptions = string(languagetool.MergeOptions(json.RawMessage(scoped.InitializationOptions), options.InitializationOptions))
		}
		if options.Configuration != nil {
			scoped.Configuration = string(languagetool.MergeOptions(json.RawMessage(scoped.Configuration), options.Configuration))
		}
	}
	return scoped.Start(startup, backend, root, l.values, handler)
}

func (model *workspaceModel) startLanguageSession(key pencodeLanguageKey, server *extensions.LanguageServer) *pencodeLanguageSession {
	state := model.languages
	if existing := state.sessions[key]; existing != nil {
		return existing
	}
	ctx, cancel := context.WithCancel(context.Background())
	session := &pencodeLanguageSession{key: key, server: server, jobs: make(chan pencodeLanguageJob, 64), cancel: cancel, done: make(chan struct{})}
	state.sessions[key] = session
	wake := model.backgroundWake()
	launch := model.languageLaunch(server)
	var project *pencodeProject
	if i := model.projectIndex(key.root); i >= 0 {
		project = model.projects[i]
	}
	launch.server.Output = model.projectOutput(project).Channel("Language Server: " + server.Label)
	backend := model.backend
	go func() {
		defer close(session.done)
		publish := func(event pencodeLanguageEvent) bool {
			event.session = session
			select {
			case state.events <- event:
				if wake != nil {
					wake()
				}
				return true
			case <-ctx.Done():
				return false
			}
		}
		handler := func(requestCtx context.Context, method string, params json.RawMessage) (any, error) {
			event := pencodeLanguageEvent{method: method, params: params}
			switch method {
			case "workspace/applyEdit", "window/showMessageRequest", "window/showDocument":
				event.reply = make(chan pencodeLanguageReply, 1)
			case "textDocument/publishDiagnostics", "window/logMessage", "window/showMessage", "$/progress", "telemetry/event", "workspace/semanticTokens/refresh":
			default:
				return nil, &lsp.ResponseError{Code: lsp.MethodNotFound, Message: method}
			}
			if !publish(event) {
				return nil, ctx.Err()
			}
			if event.reply == nil {
				return nil, nil
			}
			select {
			case reply := <-event.reply:
				return reply.result, reply.err
			case <-requestCtx.Done():
				return nil, requestCtx.Err()
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		// Extension launchers can install their language tools on first use.
		startup, stop := context.WithTimeout(ctx, 10*time.Minute)
		defer stop()
		client, err := launch.start(startup, backend, key.root, handler)
		stop()
		if err != nil {
			publish(pencodeLanguageEvent{method: "failed", err: err})
			return
		}
		defer func() {
			shutdown, stop := context.WithTimeout(context.Background(), time.Second)
			defer stop()
			_ = client.Shutdown(shutdown)
		}()
		if !publish(pencodeLanguageEvent{method: "ready", client: client}) {
			return
		}
		session.runJobs(ctx, client, publish)
	}()
	return session
}

// Keep document mutations and request sends on this ordered dispatcher. Only
// response waits run concurrently, so slow semantic tokens cannot hold edits,
// hover or completion behind a server response. Concurrency is bounded per LSP.
const pencodeLanguageConcurrency = 8

var errPencodeLanguageBusy = errors.New("语言服务请求繁忙，请稍后重试")

func (session *pencodeLanguageSession) runJobs(ctx context.Context, client *lsp.Client, publish func(pencodeLanguageEvent) bool) {
	var running sync.WaitGroup
	completed := make(chan struct{}, pencodeLanguageConcurrency)
	var pending [64]pencodeLanguageJob
	head, count, active := 0, 0, 0
	defer func() {
		session.cancel()
		running.Wait()
	}()
	for {
		if ctx.Err() != nil {
			return
		}
		var job pencodeLanguageJob
		if count > 0 && active < pencodeLanguageConcurrency {
			job, pending[head] = pending[head], pencodeLanguageJob{}
			head, count = (head+1)%len(pending), count-1
		} else {
			select {
			case <-ctx.Done():
				return
			case <-client.Done():
				publish(pencodeLanguageEvent{method: "failed", err: client.Err()})
				return
			case <-completed:
				active--
				continue
			case job = <-session.jobs:
			}
		}
		if job.update != nil {
			job = job.update.take()
		}
		// Waiting requests have a fixed-size queue. Notifications keep flowing
		// even when all response slots are occupied; no goroutines wait for slots.
		if job.method != "" && !job.notify && !job.close && !job.willSave && active == pencodeLanguageConcurrency {
			if count < len(pending) {
				pending[(head+count)%len(pending)] = job
				count++
			} else if !publish(pencodeLanguageEvent{method: "result", job: job, err: errPencodeLanguageBusy}) {
				return
			}
			continue
		}
		jobCtx := ctx
		if job.context != nil {
			jobCtx = job.context
		}
		request, stop := context.WithTimeout(jobCtx, 30*time.Second)
		cancelSession := context.AfterFunc(ctx, stop)
		finish := func() { cancelSession(); stop() }
		var err error
		switch {
		case job.close:
			err = client.CloseDocument(request, job.uri)
		case job.willSave:
			err = client.WillSave(request, job.uri)
		case job.notify:
			err = client.Notify(request, job.method, job.params)
		case job.method == "":
			err = client.SyncDocument(request, job.uri, session.server.DocumentLanguage(path.Base(string(job.uri))), job.content, job.version)
			if err == nil && job.save {
				err = client.DidSaveText(request, job.uri, job.saved)
			}
		default:
			version, exists := client.DocumentVersion(job.uri)
			if job.document != nil && job.method != "workspace/executeCommand" && (!exists || version != job.version) {
				err = &lsp.ResponseError{Code: lsp.ContentModified, Message: "document changed before request"}
				break
			}
			call, beginErr := client.BeginCall(request, job.method, job.params)
			if beginErr != nil {
				err = beginErr
				break
			}
			active++
			running.Add(1)
			go func() {
				defer running.Done()
				defer finish()
				var result json.RawMessage
				err := call.Wait(request, &result)
				publish(pencodeLanguageEvent{method: "result", job: job, result: result, err: err})
				select {
				case completed <- struct{}{}:
				case <-ctx.Done():
				}
			}()
			continue
		}
		finish()
		if job.method != "" && !job.notify || err != nil {
			if !publish(pencodeLanguageEvent{method: "result", job: job, err: err}) {
				return
			}
		}
	}
}

func (model *workspaceModel) syncLanguageDocuments() {
	state := model.languages
	if state == nil {
		return
	}
	for _, doc := range state.documents {
		doc.seen = false
	}
	visit := func(root, directory string, project *pencodeProject, file *openFile, tab *sourceTab, pane int) {
		if !file.text() || file.untitled() || file.page.Paged {
			return
		}
		var server *extensions.LanguageServer
		for _, candidate := range state.servers {
			if candidate.Match(file.Name) {
				server = candidate
				break
			}
		}
		if server == nil {
			return
		}
		doc := state.documents[file]
		if doc == nil {
			doc = &pencodeLanguageDocument{file: file, tab: tab, pane: pane, project: project, root: root, uri: lsp.FileURI(filepath.FromSlash(editorFilePath(directory, file.Path))), content: file.snapshot(), saved: file.savedContent, version: 1, servers: make(map[*pencodeLanguageSession]pencodeLanguageSynced), diagnostics: make(map[*pencodeLanguageSession][]lsp.Diagnostic)}
			state.documents[file] = doc
		}
		doc.seen = true
		if doc.content != file.snapshot() {
			doc.version++
			doc.content = file.snapshot()
			for session := range doc.diagnostics {
				model.setProblems(session, doc.uri, nil)
			}
			clear(doc.diagnostics)
		}
		doc.saved = file.savedContent
		if tools := model.builtinTools; tools != nil && tools.changing != "" && tools.changing == server.LocalID && strings.HasPrefix(server.ID, "builtin/") {
			return
		}
		session := model.startLanguageSession(pencodeLanguageKey{root, server.ID, pane}, server)
		session.used = true
		if session.client == nil || session.failed {
			return
		}
		synced, exists := doc.servers[session]
		if exists && synced.version == doc.version && synced.saveRevision == file.saveRevision {
			return
		}
		job := pencodeLanguageJob{document: doc, uri: doc.uri, content: doc.content, version: doc.version, save: exists && synced.saveRevision != file.saveRevision, saved: doc.saved}
		if synced.update.replace(job) {
			doc.servers[session] = pencodeLanguageSynced{version: doc.version, saveRevision: file.saveRevision, update: synced.update}
			return
		}
		if len(session.jobs) == cap(session.jobs) {
			return
		}
		update := &pencodeLanguageUpdate{job: job}
		select {
		case session.jobs <- pencodeLanguageJob{update: update}:
			doc.servers[session] = pencodeLanguageSynced{version: doc.version, saveRevision: file.saveRevision, update: update}
		default:
		}
	}
	if len(model.projects) > 0 {
		for _, project := range model.projects {
			for _, file := range project.Files {
				visit(project.Path, project.Path, project, file, nil, 0)
			}
		}
	} else {
		for _, file := range model.files {
			visit(model.projectPath, model.projectPath, nil, file, nil, 0)
		}
	}
	// Retire the previous comparison before opening another version of the same URI.
	tab := model.languageDiffTab()
	var closing [2]bool
	for file, doc := range state.documents {
		if doc.tab == tab && tab != nil {
			continue
		}

		if doc.seen {
			continue
		}
		closed := true
		for session := range doc.servers {
			if session.failed || state.sessions[session.key] != session {
				delete(doc.servers, session)
				continue
			}
			select {
			case session.jobs <- pencodeLanguageJob{uri: doc.uri, close: true}:
				delete(doc.servers, session)
			default:
				closed = false
			}
		}
		if closed {
			delete(state.documents, file)
		} else if doc.pane != 0 {
			closing[doc.pane-1] = true
		}
	}
	if tab != nil {
		directory := model.sourceTabRoot(tab)
		for side := range tab.languageFiles {
			if !closing[side] {
				visit(model.projectPath, directory, model.activeProjectState(), tab.languageFile(side), tab, side+1)
			}
		}
	}
	// Keep each pane's document versions isolated. A short grace period
	// lets a newly opened comparison reuse the process and its project index.
	for key, session := range state.sessions {
		if session.used {
			session.used = false
			session.idleUntil = time.Time{}
			continue
		}
		if key.root == model.projectPath || model.projectIndex(key.root) >= 0 {
			now := time.Now()
			if session.idleUntil.IsZero() {
				session.idleUntil = now.Add(30 * time.Second)
			}
			if now.Before(session.idleUntil) {
				if model.app != nil && model.app.WakeAt != nil {
					model.app.WakeAt(session.idleUntil)
				}
				continue
			}
		}
		session.cancel()
		delete(state.sessions, key)
		model.clearSessionProblems(session)
	}
}
func (model *workspaceModel) languageDocument() *pencodeLanguageDocument {
	if model.languages == nil {
		return nil
	}
	model.syncLanguageDocuments()
	return model.languages.documents[model.languageFile()]
}
func (model *workspaceModel) pollLanguageServers(world *module.Content) bool {
	state := model.languages
	if state == nil {
		return false
	}
	model.syncLanguageDocuments()
	changed := false
	for range 128 {
		select {
		case event := <-state.events:
			if state.sessions[event.session.key] != event.session {
				continue
			}
			if event.method != "textDocument/publishDiagnostics" && event.method != "workspace/semanticTokens/refresh" && event.method != "window/logMessage" && event.method != "window/showMessage" && !(event.method == "result" && (event.job.semantic || event.job.folding)) {
				changed = true
			}
			switch event.method {
			case "ready":
				event.session.client = event.client
				model.logLanguageOutput(event.session, model.tr("语言服务已启动"))
				model.syncLanguageDocuments()
			case "failed":
				event.session.failed = true
				model.clearSessionProblems(event.session)
				model.logLanguageOutput(event.session, fmt.Sprintf("[Error] %v", event.err))
				for _, doc := range state.documents {
					delete(doc.diagnostics, event.session)
					if doc.semantic != nil && doc.semantic.session == event.session {
						doc.semantic = nil
					}
				}
				model.setActiveStatus(fmt.Sprintf("LSP %s：%v", event.session.server.Label, event.err))
			case "textDocument/publishDiagnostics":
				var p lsp.PublishDiagnosticsParams
				if json.Unmarshal(event.params, &p) != nil {
					continue
				}
				stale := false
				for _, doc := range state.documents {
					if doc.uri != p.URI || doc.root != event.session.key.root || doc.pane != event.session.key.pane {
						continue
					}
					stale = p.Version != nil && *p.Version != doc.version
					if !stale {
						doc.diagnostics[event.session] = p.Diagnostics
					}
					break
				}
				if !stale && event.session.key.pane == 0 {
					changed = model.setProblems(event.session, p.URI, p.Diagnostics) || changed
				}
			case "workspace/applyEdit":
				var p struct {
					Edit lsp.WorkspaceEdit `json:"edit"`
				}
				reply := event.reply
				complete := func(err error) {
					result := map[string]any{"applied": err == nil}
					if err != nil {
						result["failureReason"] = err.Error()
					}
					select {
					case reply <- pencodeLanguageReply{result: result}:
					default:
					}
				}
				err := json.Unmarshal(event.params, &p)
				if err == nil {
					err = model.applyLanguageWorkspaceEdit(event.session, p.Edit, complete)
				}
				if err != nil {
					complete(err)
				}
			case "window/showDocument":
				var p struct {
					Selection *lsp.Range `json:"selection"`
					URI       lsp.URI    `json:"uri"`
					External  bool       `json:"external"`
				}
				state.panel.session = event.session
				success := json.Unmarshal(event.params, &p) == nil && !p.External && model.navigateLanguageLocation(world, lsp.Location{URI: p.URI}, p.Selection)
				event.reply <- pencodeLanguageReply{result: map[string]bool{"success": success}}
			case "window/showMessageRequest":
				// Surface the request and its actions; the server receives the selected
				// action only after the user clicks it (or null when dismissed).
				model.showLanguageMessage(event)
			case "window/logMessage", "window/showMessage":
				var p struct {
					Message string `json:"message"`
					Type    int    `json:"type"`
				}
				if json.Unmarshal(event.params, &p) == nil {
					model.logLanguageOutput(event.session, fmt.Sprintf("[%s] %s", languageMessageLevel(p.Type), p.Message))
					model.refreshRegion(world, pencodeRefreshOutput)
				}
			case "workspace/semanticTokens/refresh":
				for _, doc := range state.documents {
					if doc.semantic != nil && doc.semantic.session == event.session {
						doc.semantic.requested = 0
						doc.semantic.resultID = ""
					}
				}
			case "result":
				if event.job.folding {
					model.acceptLanguageFolds(event)
					continue
				}
				if event.job.semantic {
					model.acceptLanguageSemantic(event)
					model.refreshRegion(world, pencodeRefreshEditor)
					continue
				}
				if event.err != nil {
					if event.job.hover {
						if event.job.token == model.languageUI.hover.token {
							model.cancelLanguageHover()
						}
						continue
					}
					if event.job.token == state.panel.token {
						state.panel.pending = false
					}
					if event.job.automatic {
						continue
					}
					if !errors.Is(event.err, context.Canceled) {
						model.setActiveStatus("LSP：" + event.err.Error())
						if event.job.token == state.panel.token {
							state.panel.body = event.err.Error()
						}
					}
					continue
				}
				model.acceptLanguageResult(world, event)
			}
		default:
			model.scheduleLanguageSemantic()
			model.scheduleLanguageFolds()
			return changed
		}
	}
	return changed
}

func (model *workspaceModel) prepareLanguageSave(file *openFile) {
	state := model.languages
	if state != nil {
		model.syncLanguageDocuments()
		if doc := state.documents[file]; doc != nil {
			for session := range doc.servers {
				if session.client == nil || session.failed {
					continue
				}
				// Only servers that negotiated willSave receive it.
				select {
				case session.jobs <- pencodeLanguageJob{method: "textDocument/willSave", uri: doc.uri, notify: true, willSave: true}:
				default:
				}
			}
		}
	}

}

func (m *workspaceModel) logLanguageOutput(session *pencodeLanguageSession, message string) {
	var project *pencodeProject
	if i := m.projectIndex(session.key.root); i >= 0 {
		project = m.projects[i]
	}
	m.logProjectOutput(project, "Language Server: "+session.server.Label, message)
}
