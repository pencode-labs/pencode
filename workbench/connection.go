package workbench

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/configuration"
	"github.com/pencode-labs/pencode/connection"
	"github.com/pencode-labs/pencode/remote"
)

type pencodeDial func(context.Context, connection.Profile, func(string)) (*client.Client, error)

func (model *workspaceModel) historyProject() string {
	if project := model.activeProjectState(); project != nil && project.historyKey != "" {
		return project.historyKey
	}
	return model.projectPath
}

type pencodeConnectionProject struct {
	project *pencodeProject // Identity only; the worker never dereferences it.
	files   []*openFile
}

type pencodeRemoteLink struct {
	connectedAt time.Time
	backend     *client.Client
	watchCancel context.CancelFunc
	profile     connection.Profile
	rapidLosses int
	lostHandled bool
}

type pencodeAuthenticationRequest struct {
	ctx    context.Context
	answer chan string
	prompt remote.AuthenticationPrompt
}

type pencodeConnectionResult struct {
	configuration configuration.Snapshot
	err           error
	backend       *client.Client
	profile       connection.Profile
	projects      []pencodeConnectionProject
	restored      []connection.RestoredProject
	restore       bool
}

type pencodeConnection struct {
	picker              pencodeProjectPicker
	connectedAt         time.Time
	passwordRequest     *pencodeAuthenticationRequest
	vault               *connection.ProfileVault
	vaultRecent         *pencodeRecentProject
	profileLoadError    error
	done                chan struct{}
	cancel, watchCancel context.CancelFunc
	passwords           chan *pencodeAuthenticationRequest
	dial                pencodeDial
	progress            chan string
	results             chan pencodeConnectionResult
	links               map[connection.Endpoint]*pencodeRemoteLink
	launchProfile       connection.Profile
	workspaceProfile    connection.Profile
	profile, form       connection.Profile
	message             string
	namespace           string
	password            string
	port                string
	recentProject       string
	profiles            []connection.Profile
	typeOptions         [3]htmlui.VNode
	edit                int
	rapidLosses         int
	menu                int
	menuX, menuY        float32
	messageError        bool
	kind                connectionKind
	optionsExpanded     bool
	lostHandled         bool
	busy, launch        bool
	open, formOpen      bool
	passwordFocus       bool
	restoring           bool
	pickProject         bool
	vaultExists         bool
	vaultPrompt         bool
}

type connectionKind uint8

const (
	connectionSSH connectionKind = iota
	connectionWebSocket
	connectionTCP
)

func profileConnectionKind(profile connection.Profile) connectionKind {
	switch {
	case profile.WebSocket.Address != "":
		return connectionWebSocket
	case profile.TCP.Address != "":
		return connectionTCP
	default:
		return connectionSSH
	}
}

func (c *pencodeConnection) setMessage(message string, failed bool) {
	c.message, c.messageError = message, failed
}

// ConfigureConnection enables the shared local/remote lifecycle. Tests may inject
// a dial function without spawning an editor or using an external host.
func (s *Session) ConfigureConnection(dial func(context.Context, connection.Profile, func(string)) (*client.Client, error), initial connection.Profile) {
	form := connection.Profile{}
	if initial.Remote() {
		form = initial
	}
	s.connection = &pencodeConnection{dial: dial, launchProfile: initial, form: form, edit: -1, menu: -1, launch: initial.Remote(),
		kind:    profileConnectionKind(initial),
		results: make(chan pencodeConnectionResult, 1), progress: make(chan string, 1),
		links: make(map[connection.Endpoint]*pencodeRemoteLink), passwords: make(chan *pencodeAuthenticationRequest, 1)}
	s.connection.loadProfiles()
	if s.window != nil && s.window.restore != nil {
		s.connection.launchProfile = s.window.restore.Profile
	}
	if form.SSH.Port != 0 {
		s.connection.port = strconv.Itoa(int(form.SSH.Port))
	}
}

func (c *pencodeConnection) stop() {
	c.picker.stop()
	for _, link := range c.links {
		if link.watchCancel != nil {
			link.watchCancel()
		}
		if link.backend != nil {
			_ = link.backend.Close()
		}
	}
	c.password, c.passwordRequest = "", nil
	if c.watchCancel != nil {
		c.watchCancel()
		c.watchCancel = nil
	}
	if c.cancel != nil {
		c.cancel()
		<-c.done
		c.cancel = nil
	}
	select {
	case result := <-c.results:
		if result.backend != nil {
			_ = result.backend.Close()
		}
	default:
	}
}

func (s *Session) watchConnection(wake func()) {
	c := s.connection
	if c == nil || s.backend == nil || c.watchCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.watchCancel = cancel
	backend := s.backend
	go func() {
		select {
		case <-ctx.Done():
		case <-backend.Done():
			if wake != nil {
				wake()
			}
		}
	}()
}

// Retire all readers and handles before replacing a connection. The text,
// piece trees, undo stacks, source drafts and terminal screens remain local.
func (model *workspaceModel) retireConnection(closeBackend bool) {
	model.closeProjectWorkers()
	model.closePorts()
	model.stopFileIO()
	model.fileClose = pencodeCloseRequest{}
	if model.closing.saveID != 0 {
		model.closing.saveID = 0
		model.closing.error = model.tr("连接已断开，请在重连后重试保存")
	}
	s := model.session
	if closeBackend && s.backend != nil {
		_ = s.backend.Close()
		s.closeSettingsWriter(s.backend)
	}
	s.market.stop()
	s.extensions.Close()
	s.extensions = nil
	model.closeActions()
	model.removeDebugTemplates("extensions/")
	model.closeLanguageServers()
	model.closeCustomEditors()
	for view := range s.views {
		view.model.closeHighlightWorker()
		view.model.closeQuickWorker()
		view.model.closeFolderSearch(nil)
		view.model.closeFolderSearchWorker()
		view.model.closeHoverWorker()
		view.model.closeReferenceWorker()
	}
	for _, terminals := range model.terminalGroups {
		for _, item := range terminals.items {
			item.session.Close()
			if !item.exited {
				item.label += model.tr("（连接已断开）")
			}
			item.exited = true
		}
	}
	for _, project := range model.projects {
		project.stopScan()
		project.stopWatch()
		project.sourceControl.stop()
		project.index = 0
		for _, file := range project.Files {
			file.closeDocument()
			file.pageLoading = false
		}
	}
	model.sourceControl.stop()
}

func (model *workspaceModel) beginConnection(profile connection.Profile, retry bool) {
	s := model.session
	if s == nil || s.connection == nil || s.connection.busy {
		return
	}
	c := s.connection
	c.pickProject = false
	if profile.Remote() {
		if err := profile.Validate(); err != nil {
			c.setMessage(err.Error(), true)
			return
		}
	}
	if c.dial == nil {
		return
	}
	restore := !profile.Remote()
	if profile.Remote() {
		link := c.links[profile.Endpoint()]
		if link == nil {
			link = &pencodeRemoteLink{profile: profile}
			c.links[profile.Endpoint()] = link
		}
		restore = s.backend == link.backend && link.backend != nil
		if !retry {
			link.rapidLosses = 0
		}
		if link.watchCancel != nil {
			link.watchCancel()
			link.watchCancel = nil
		}
		if link.backend != nil && !restore {
			_ = link.backend.Close()
			s.closeSettingsWriter(link.backend)
		}
		link.lostHandled = true
	}
	if !retry && restore {
		c.rapidLosses = 0
	}
	var projects []connection.Project
	var identities []pencodeConnectionProject
	if restore {
		projects = make([]connection.Project, len(model.projects))
		identities = make([]pencodeConnectionProject, len(model.projects))
		for i, project := range model.projects {
			projects[i].Path = project.Path
			identities[i].project = project
			for _, file := range project.Files {
				if file.untitled() {
					continue
				}
				projects[i].Files = append(projects[i].Files, connection.File{Path: file.Path, Mode: file.openMode()})
				identities[i].files = append(identities[i].files, file)
			}
		}
		if c.watchCancel != nil {
			c.watchCancel()
			c.watchCancel = nil
		}
		model.retireConnection(true)
		c.lostHandled = true
	}
	c.profile = profile
	c.busy, c.restoring = true, restore
	c.setMessage(model.tr("正在连接…"), false)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	c.cancel, c.done = cancel, make(chan struct{})
	done, wake, dial := c.done, model.backgroundWake(), c.dial
	go func() {
		defer close(done)
		defer cancel()
		report := func(message string) {
			select {
			case <-c.progress:
			default:
			}
			select {
			case c.progress <- message:
			default:
			}
			if wake != nil {
				wake()
			}
		}
		prompt := func(ctx context.Context, message remote.AuthenticationPrompt) (string, error) {
			return c.requestAuthentication(ctx, message, wake)
		}
		ctx = remote.WithPrompt(ctx, prompt)
		result := pencodeConnectionResult{profile: profile, projects: identities, restore: restore}
		attempts := 1
		if retry {
			attempts = 3
		}
		for attempt := range attempts {
			if attempt > 0 {
				report(fmt.Sprintf("连接中断，正在进行第 %d 次重连…", attempt+1))
				timer := time.NewTimer(time.Duration(attempt) * time.Second)
				select {
				case <-ctx.Done():
					timer.Stop()
				case <-timer.C:
				}
			}
			if ctx.Err() != nil {
				result.err = ctx.Err()
				break
			}
			result.backend, result.err = dial(ctx, profile, report)
			if result.err == nil {
				break
			}
		}
		if result.err == nil && restore && runtime.GOOS != "js" {
			result.configuration, result.err = result.backend.ReadConfiguration(ctx)
		}
		if result.err == nil && restore {
			report("正在恢复工作区和文档…")
			result.restored = connection.Restore(ctx, result.backend, projects)
			if err := ctx.Err(); err != nil {
				result.err = err
			}
		}
		if result.err != nil && result.backend != nil {
			_ = result.backend.Close()
			result.backend = nil
		}
		// One attempt owns the only result slot, including cancellation. The
		// foreground must always observe completion and leave the busy state.
		c.results <- result
		if wake != nil {
			wake()
		}
	}()
}

func (model *workspaceModel) pollConnection() bool {
	s := model.session
	if s == nil || s.connection == nil {
		return false
	}
	c := s.connection
	if c.launch {
		c.launch = false
		model.beginConnection(c.form, false)
		if c.busy {
			c.recentProject = c.form.Directory
		}
		return true
	}
	changed := model.pollProjectPicker()
	select {
	case request := <-c.passwords:
		if request.ctx.Err() == nil {
			c.picker.stop()
			c.picker.open = false
			c.passwordRequest, c.password, c.passwordFocus = request, "", true
			c.open, c.formOpen, c.menu = true, false, -1
		}
		changed = true
	default:
	}
	if c.passwordRequest != nil && c.passwordRequest.ctx.Err() != nil {
		model.clearConnectionPassword()
		changed = true
	}
	select {
	case message := <-c.progress:
		c.setMessage(message, false)
		changed = true
	default:
	}
	select {
	case result := <-c.results:
		<-c.done
		select {
		case <-c.progress:
		default:
		}
		c.cancel, c.done, c.busy, c.restoring = nil, nil, false, false
		model.clearConnectionPassword()
		if result.err != nil {
			c.pickProject = false
			c.recentProject = ""
			c.setMessage(model.tr("连接失败：")+result.err.Error(), true)
			c.open = true
			model.logOutput(remote.OutputChannelName, c.message)
			return true
		}
		if result.profile.Remote() {
			link := c.links[result.profile.Endpoint()]
			link.backend, link.profile = result.backend, result.profile
			link.connectedAt, link.lostHandled = time.Now(), false
			s.watchRemoteLink(link, model.backgroundWake())
		}
		if result.restore {
			model.acceptConnection(result)
		} else {
			c.setMessage(model.tr("远程服务已连接"), false)
		}
		if directory := c.recentProject; directory != "" {
			c.recentProject = ""
			if result.profile.Remote() {
				model.openRecentRemoteProject(result.profile, directory)
			} else if err := model.loadProject(directory); err != nil {
				model.status = err.Error()
			}
		}
		if c.pickProject {
			c.pickProject = false
			model.openRemoteProject(result.profile)
		}
		return true
	default:
	}
	if !c.busy {
		for _, link := range c.links {
			if link.backend == nil || link.backend == s.backend || link.lostHandled {
				continue
			}
			select {
			case <-link.backend.Done():
				if time.Since(link.connectedAt) >= 30*time.Second {
					link.rapidLosses = 0
				}
				link.rapidLosses++
				if link.rapidLosses > 3 {
					link.lostHandled, c.open = true, true
					c.setMessage(model.tr("连接连续中断，已停止自动重连；请检查远程服务后手动重连"), true)
				} else {
					model.beginConnection(link.profile, true)
				}
				return true
			default:
			}
		}
	}
	if !c.busy && !c.lostHandled && s.backend != nil {
		select {
		case <-s.backend.Done():
			model.logOutput(remote.OutputChannelName, "[ERROR] "+fmt.Sprintf(model.tr("连接已断开：%v"), s.backend.Err()))
			if time.Since(c.connectedAt) >= 30*time.Second {
				c.rapidLosses = 0
			}
			c.rapidLosses++
			if c.rapidLosses > 3 {
				c.lostHandled, c.open = true, true
				c.setMessage(model.tr("连接连续中断，已停止自动重连；请检查远程服务后手动重连"), true)
				model.retireConnection(true)
				return true
			}
			model.beginConnection(c.workspaceProfile, true)
			return true
		default:
		}
	}
	return changed
}

func (model *workspaceModel) acceptConnection(result pencodeConnectionResult) {
	s, backend := model.session, result.backend
	c := s.connection
	// Removing old registrations must not persist their temporary fallbacks.
	if runtime.GOOS != "js" {
		model.settingsPath = ""
	}
	model.unloadContributions("extensions/", "peb://")
	clear(model.extensionStates)
	model.extensionFeedback = ""
	s.backend, model.backend = backend, backend
	if runtime.GOOS != "js" {
		model.applyConfiguration(result.configuration, result.profile.Remote())
	}
	for view := range s.views {
		view.model.backend = backend
	}
	conflicts := 0
	for i, identity := range result.projects {
		project := identity.project
		index := model.projectIndex(project.Path)
		if index < 0 || model.projects[index] != project {
			for _, file := range result.restored[i].Files {
				if file.Document != nil {
					file.Document.Release()
				}
			}
			if workspace := result.restored[i].Workspace; workspace.ID != 0 {
				model.queueWorkspaceRelease(backend, workspace.ID)
			}
			continue
		}
		restored := result.restored[i]
		project.backend, project.workspace = backend, restored.Workspace
		project.sourceControl.Snapshot.Repository.Backend = backend
		project.sourceControl.Snapshot.Repository.Context = nil
		if restored.Err != nil {
			project.Status = model.tr("工作区恢复失败：") + restored.Err.Error()
			conflicts++
			continue
		}
		for j, file := range identity.files {
			state := restored.Files[j]
			if project.Files[file.Path] != file {
				if state.Document != nil {
					state.Document.Release()
				}
				continue
			}
			if file.page.Paged {
				// A new connection has a fresh server-side piece table. Never
				// attach an old window to its first page or claim off-page edits
				// survived the loss of that table.
				if file.Dirty || state.Err != nil {
					if state.Document != nil {
						state.Document.Release()
					}
					project.Status = model.tr("大文件连接已中断，未保存分段无法自动恢复；当前段已保留，请重新加载")
					conflicts++
					continue
				}
				file.document = state.Document
				file.contentSnapshot, file.savedContent = snapshotText(state.Disk), snapshotText(state.Disk)
				file.pencodeEditHistory, file.editorView = pencodeEditHistory{}, pencodeEditorView{}
				file.initPage()
				continue
			}
			if state.Err != nil || !snapshotText(state.Disk).Equal(file.savedContent) && state.Disk != file.content() {
				if state.Document != nil {
					state.Document.Release()
				}
				file.Dirty = true
				conflicts++
				continue
			}
			file.document = state.Document
			file.unsupported = state.Document == nil
			file.editorGeneration = 0
			if state.Disk == file.content() {
				file.savedContent, file.Dirty = snapshotText(state.Disk), false
			}
			if file.document != nil {
				file.document.Update("", file.content(), -1, 0, 0)
			}
		}
		model.startProjectWatch(project)
		model.startProjectScan(project, treeScanDisk)
	}
	c.launchProfile = connection.Profile{}
	c.workspaceProfile, c.namespace = result.profile, result.profile.Namespace()
	if !result.profile.Remote() {
		s.localBackend = backend
	}
	c.connectedAt = time.Now()
	c.lostHandled, c.open = false, false
	c.setMessage(model.tr("已连接；未保存内容和撤销历史已保留"), false)
	if conflicts > 0 {
		c.setMessage(fmt.Sprintf(model.tr("已连接；%d 项恢复失败或远端内容已变化，本地内容已保留，请比较或重新加载后保存"), conflicts), true)
		c.open = true
	}
	model.syncActiveProjectFields()
	model.resetHighlight()
	s.startExtensions(model)
	if s.market.catalogStarted {
		model.startMarketOperation(pencodeMarketRead, "", "")
	}
	s.watchConnection(model.backgroundWake())
	if model.activeProjectState() != nil {
		model.refreshSourceControl()
	}
}

type pencodeConnectionProps struct {
	Model   *workspaceModel
	Profile connection.Profile
	Index   int
}

type pencodeConnectionState struct{}

func (model *workspaceModel) connectionConnected(profile connection.Profile) bool {
	s := model.session
	if s == nil || s.connection == nil {
		return false
	}
	link := s.connection.links[profile.Endpoint()]
	return link != nil && link.backend != nil && link.backend.Err() == nil && !link.lostHandled
}

func renderPencodeConnection(c module.ContentRenderContext[pencodeConnectionProps, pencodeConnectionState], view *htmlui.View) {
	p := c.Props
	if p == nil || p.Model == nil || p.Model.session == nil || p.Model.session.connection == nil {
		return
	}
	manager := p.Model.session.connection
	connected := p.Model.connectionConnected(p.Profile)
	class := "pencode-connection-row"
	if connected {
		class += " connected"
	}
	view.Attr("row", "class", class)
	dotClass := "pencode-connection-dot"
	if connected {
		dotClass += " connected"
	}
	view.Attr("dot", "class", dotClass)
	view.Text("name", p.Profile.Label())
	for _, item := range []struct{ ref, text string }{{"project", "打开远端项目"}, {"more", "更多操作"}} {
		view.Attr(item.ref, "title", p.Model.tr(item.text))
		view.Attr(item.ref, "aria-label", p.Model.tr(item.text))
	}
	view.Text("host", p.Profile.Address())
	view.Attr("project", "id", fmt.Sprintf("connection-project-%d", p.Index))
	view.Attr("more", "id", fmt.Sprintf("connection-more-%d", p.Index))
	view.Attr("more-icon", "src", p.Model.themedIcon("icons/ellipsis.svg", "icon.foreground"))
	view.Attr("project-icon", "src", p.Model.themedIcon("icons/folder-opened.svg", "icon.foreground"))
	view.Event("more", htmlui.EventClick)
	view.Event("project", htmlui.EventClick)
	if manager.menu == p.Index {
		view.Attr("more", "aria-expanded", "true")
	} else {
		view.Attr("more", "aria-expanded", "false")
	}
	if connected {
		view.RemoveAttr("project", "disabled")
	} else {
		view.Attr("project", "disabled", "")
	}
}

func handlePencodeConnection(c *module.ContentEventContext[pencodeConnectionProps, pencodeConnectionState]) {
	p := c.Props
	if p == nil || p.Model == nil || p.Model.session == nil || p.Model.session.connection == nil {
		return
	}
	manager := p.Model.session.connection
	switch c.Ref {
	case "more":
		if manager.menu == p.Index {
			manager.menu = -1
			break
		}
		manager.menu = p.Index
		// Anchor the overlay menu to the button so opening it never grows the list.
		root, rootOK := c.World.HTMLNode(p.Model.surface, "pencode-root")
		anchor, anchorOK := c.World.HTMLNode(p.Model.surface, fmt.Sprintf("connection-more-%d", p.Index))
		area, areaOK := root.Bounds()
		box, boxOK := anchor.Bounds()
		if rootOK && anchorOK && areaOK && boxOK && area.Width > 0 && area.Height > 0 {
			const menuWidth, menuHeight, gap, margin = float32(164), float32(134), float32(4), float32(8)
			x := min(max(box.X+box.Width-menuWidth-area.X, margin), max(margin, area.Width-menuWidth-margin))
			y := box.Y + box.Height + gap - area.Y
			if y+menuHeight > area.Height-margin {
				y = max(margin, box.Y-area.Y-menuHeight-gap)
			}
			manager.menuX, manager.menuY = x, y
		}
	case "project":
		manager.menu = -1
		if p.Model.connectionConnected(p.Profile) {
			p.Model.openRemoteProject(p.Profile)
		}
	}
	markPencodeRootDirtyByModel(c.World, p.Model)
}

func (model *workspaceModel) retryConnection(profile connection.Profile) {
	model.session.connection.rapidLosses = 0
	if link := model.session.connection.links[profile.Endpoint()]; link != nil {
		link.rapidLosses = 0
	}
	model.beginConnection(profile, true)
}

func (model *workspaceModel) saveConnectionForm() {
	c := model.session.connection
	profile := c.form
	profile.Name = strings.TrimSpace(profile.Name)
	profile.SSH.Host = strings.TrimSpace(profile.SSH.Host)
	switch c.kind {
	case connectionWebSocket:
		profile.SSH = remote.Target{}
		profile.TCP = remote.TCPTarget{}
		profile.WebSocket.Address = strings.TrimSpace(profile.WebSocket.Address)
	case connectionTCP:
		profile.SSH = remote.Target{}
		profile.WebSocket = remote.WebSocketTarget{}
		profile.TCP.Address = strings.TrimSpace(profile.TCP.Address)
	default:
		profile.WebSocket, profile.TCP = remote.WebSocketTarget{}, remote.TCPTarget{}
		if profile.Name == "" {
			c.setMessage(model.tr("请输入显示名称"), true)
			return
		}
		port, err := strconv.ParseUint(strings.TrimSpace(c.port), 10, 16)
		if strings.TrimSpace(c.port) == "" {
			port, err = 0, nil
		}
		if err != nil || c.port != "" && port == 0 {
			c.setMessage(model.tr("SSH 端口必须在 1–65535 之间"), true)
			return
		}
		profile.SSH.Port = uint16(port)
	}
	if err := profile.Validate(); err != nil {
		c.setMessage(model.tr(err.Error()), true)
		return
	}
	if runtime.GOOS == "js" && c.vault == nil {
		model.promptBrowserVault()
		return
	}
	if profile.Name == "" {
		profile.Name = profile.Address()
	}
	for index := range c.profiles {
		if index != c.edit && c.profiles[index].Name == profile.Name {
			c.setMessage(model.tr("显示名称已存在"), true)
			return
		}
	}
	profiles := make([]connection.Profile, len(c.profiles), len(c.profiles)+1)
	copy(profiles, c.profiles)
	var previous connection.Profile
	active := false
	if c.edit >= 0 && c.edit < len(profiles) {
		previous = profiles[c.edit]
		active = model.connectionConnected(previous)
		profiles[c.edit] = profile
	} else {
		profiles = append(profiles, profile)
	}
	if err := c.saveProfiles(profiles); err != nil {
		c.setMessage(model.tr("连接设置保存失败：")+model.tr(err.Error()), true)
		return
	}
	c.profiles, c.form, c.formOpen, c.edit = profiles, profile, false, -1
	c.setMessage(model.tr("已保存远程连接"), false)
	if link := c.links[previous.Endpoint()]; link != nil && previous.Endpoint() == profile.Endpoint() {
		link.profile = profile
		if c.workspaceProfile.Endpoint() == profile.Endpoint() {
			c.workspaceProfile = profile
		}
	} else if active {
		model.beginConnection(profile, false)
	}
}

func (model *workspaceModel) removeConnection(index int, profile connection.Profile) {
	c := model.session.connection
	if index < 0 || index >= len(c.profiles) || c.profiles[index] != profile {
		return
	}
	if model.connectionConnected(profile) {
		c.setMessage(model.tr("请先退出连接，再删除此远程连接"), true)
		return
	}
	profiles := make([]connection.Profile, len(c.profiles)-1)
	copy(profiles, c.profiles[:index])
	copy(profiles[index:], c.profiles[index+1:])
	if err := c.saveProfiles(profiles); err != nil {
		c.setMessage(model.tr("连接设置保存失败：")+model.tr(err.Error()), true)
		return
	}
	c.profiles = profiles
	c.setMessage(model.tr("已删除远程连接"), false)
}

func (model *workspaceModel) connectionEvent(ref, value string) bool {
	if !strings.HasPrefix(ref, "connection-") {
		return false
	}
	if model.session == nil || model.session.connection == nil {
		return true
	}
	c := model.session.connection
	if strings.HasPrefix(ref, "connection-project-") {
		model.projectPickerEvent(ref, value)
		return true
	}
	switch ref {
	case "connection-menu-edit", "connection-menu-retry", "connection-menu-disconnect", "connection-menu-delete":
		if c.menu < 0 || c.menu >= len(c.profiles) {
			break
		}
		index, profile := c.menu, c.profiles[c.menu]
		c.menu = -1
		switch ref {
		case "connection-menu-edit":
			c.form, c.formOpen, c.edit = profile, true, index
			c.kind = profileConnectionKind(profile)
			c.optionsExpanded = profile.SSH.IdentityFile != "" || profile.Directory != ""
			c.port = ""
			if profile.SSH.Port != 0 {
				c.port = strconv.Itoa(int(profile.SSH.Port))
			}
			c.setMessage("", false)
		case "connection-menu-retry":
			if model.connectionConnected(profile) {
				model.retryConnection(profile)
			} else {
				model.beginConnection(profile, false)
			}
		case "connection-menu-disconnect":
			if model.connectionConnected(profile) {
				model.disconnectRemote(profile)
			}
		case "connection-menu-delete":
			model.removeConnection(index, profile)
		}
	case "connection-open":
		c.open, c.menu = !c.open, -1
		if c.open {
			model.requestBrowserUnlock()
			model.quickOpen, model.settingsOpen = false, false
			if model.market != nil {
				model.market.open = false
			}
		} else {
			c.formOpen = false
			if c.vaultPrompt {
				model.clearConnectionPassword()
			}
			c.picker.stop()
			c.picker.open = false
		}
	case "connection-close":
		if c.vaultPrompt {
			model.clearConnectionPassword()
		}
		c.pickProject = false
		c.picker.stop()
		c.picker.open = false
		c.open, c.formOpen, c.menu = false, false, -1
	case "connection-add":
		if model.requestBrowserUnlock() {
			break
		}
		c.form, c.port = connection.Profile{}, ""
		c.kind = connectionSSH
		if runtime.GOOS == "js" {
			c.kind = connectionWebSocket
		}
		c.optionsExpanded = false
		c.setMessage("", false)
		c.formOpen, c.edit, c.menu = true, -1, -1
	case "connection-form-close", "connection-form-cancel":
		c.formOpen, c.edit, c.menu = false, -1, -1
		c.setMessage("", false)
	case "connection-name":
		c.form.Name = value
	case "connection-type":
		switch value {
		case "websocket":
			c.kind = connectionWebSocket
		case "tcp":
			c.kind = connectionTCP
		default:
			c.kind = connectionSSH
		}
		c.setMessage("", false)
	case "connection-address":
		if c.kind == connectionTCP {
			c.form.TCP.Address = value
		} else {
			c.form.WebSocket.Address = value
		}
	case "connection-token":
		if c.kind == connectionTCP {
			c.form.TCP.Token = value
		} else {
			c.form.WebSocket.Token = value
		}
	case "connection-host":
		c.form.SSH.Host = value
	case "connection-port":
		c.port = value
	case "connection-toggle-options":
		c.optionsExpanded = !c.optionsExpanded
	case "connection-identity":
		c.form.SSH.IdentityFile = value
	case "connection-directory":
		c.form.Directory = value
	case "connection-save":
		model.saveConnectionForm()
	case "connection-password":
		c.password = value
	case "connection-password-submit":
		if c.vaultPrompt {
			model.unlockBrowserVault()
			break
		}
		if request := c.passwordRequest; request != nil && !strings.ContainsAny(c.password, "\r\n") {
			answer := c.password
			if request.prompt.Confirm {
				answer = "yes"
			}
			select {
			case request.answer <- answer:
			default:
			}
			model.clearConnectionPassword()
		}
	case "connection-password-cancel":
		if c.cancel != nil {
			c.cancel()
		}
		model.clearConnectionPassword()
	case "connection-cancel":
		if c.cancel != nil {
			c.cancel()
		}
	}
	return true
}

func (model *workspaceModel) renderConnection(view *htmlui.View, definition *htmlui.Definition[pencodeConnectionProps, pencodeConnectionState]) {
	view.Event("connection-open", htmlui.EventClick)
	if model.session == nil || model.session.connection == nil {
		return
	}
	c := model.session.connection
	panelClass := "pencode-connection"
	if c.formOpen || c.passwordRequest != nil {
		panelClass += " form-open"
	}
	view.Attr("connection-panel", "class", panelClass)
	view.Attr("connection-open", "title", model.tr("远程管理"))
	view.Attr("connection-close-icon", "src", model.themedIcon("icons/close.svg", "icon.foreground"))
	view.Attr("connection-form-close-icon", "src", model.themedIcon("icons/close.svg", "icon.foreground"))
	view.Text("connection-feedback", c.message)
	feedbackClass, feedbackRole, feedbackLive := "pencode-connection-feedback", "status", "polite"
	if c.messageError {
		feedbackClass, feedbackRole, feedbackLive = "pencode-connection-feedback error", "alert", "assertive"
	}
	view.Attr("connection-feedback", "class", feedbackClass)
	view.Attr("connection-feedback", "role", feedbackRole)
	view.Attr("connection-feedback", "aria-live", feedbackLive)
	for _, ref := range [...]string{"connection-menu-edit", "connection-menu-retry", "connection-menu-disconnect", "connection-menu-delete"} {
		view.Event(ref, htmlui.EventClick)
	}
	if c.menu >= 0 && c.menu < len(c.profiles) {
		view.RemoveAttr("connection-menu", "hidden")
		view.Attr("connection-menu", "style", fmt.Sprintf("left:%gpx;top:%gpx", c.menuX, c.menuY))
		if model.connectionConnected(c.profiles[c.menu]) {
			view.RemoveAttr("connection-menu-disconnect", "disabled")
			view.Attr("connection-menu-delete", "disabled", "")
		} else {
			view.Attr("connection-menu-disconnect", "disabled", "")
			view.RemoveAttr("connection-menu-delete", "disabled")
		}
		if c.busy {
			view.Attr("connection-menu-retry", "disabled", "")
		} else {
			view.RemoveAttr("connection-menu-retry", "disabled")
		}
	} else {
		view.Attr("connection-menu", "hidden", "")
	}
	if c.passwordRequest != nil {
		c.open = true
		view.RemoveAttr("connection-password-form", "hidden")
		if c.vaultPrompt {
			title, submit := "解锁远程连接", "解锁"
			if !c.vaultExists {
				title, submit = "设置连接口令", "加密并保存"
			}
			view.Text("connection-password-title", model.tr(title))
			view.Text("connection-password-label", model.tr("连接口令"))
			view.Text("connection-password-prompt", c.message)
			view.Text("connection-password-note", model.tr("连接令牌会加密保存在浏览器中。重新打开页面后需输入此口令。"))
			view.Text("connection-password-submit", model.tr(submit))
			view.RemoveAttr("connection-password", "hidden")
			view.RemoveAttr("connection-password-label", "hidden")
		} else if c.passwordRequest.prompt.Confirm {
			view.Text("connection-password-prompt", c.passwordRequest.prompt.Text)
			view.Text("connection-password-title", model.tr("确认 SSH 主机"))
			view.Text("connection-password-note", model.tr("首次连接此主机。请核对上方主机指纹，确认后将记录到 SSH known_hosts。"))
			view.Text("connection-password-submit", model.tr("信任并连接"))
			view.Attr("connection-password", "hidden", "")
			view.Attr("connection-password-label", "hidden", "")
		} else {
			view.Text("connection-password-prompt", c.passwordRequest.prompt.Text)
			view.Text("connection-password-label", model.tr("密码或密钥口令"))
			view.Text("connection-password-title", model.tr("SSH 身份验证"))
			view.Text("connection-password-note", model.tr("密码仅用于本次认证，不会保存；断线重连时会重新询问。"))
			view.Text("connection-password-submit", model.tr("连接"))
			view.RemoveAttr("connection-password", "hidden")
			view.RemoveAttr("connection-password-label", "hidden")
		}
	} else {
		view.Attr("connection-password-form", "hidden", "")
	}
	view.Event("connection-password", htmlui.EventInput)
	view.Event("connection-password-submit", htmlui.EventClick)
	view.Event("connection-password-cancel", htmlui.EventClick)
	view.Attr("connection-password", "value", c.password)
	if c.open && !c.picker.open {
		view.RemoveAttr("connection-panel", "hidden")
	} else {
		view.Attr("connection-panel", "hidden", "")
		view.Attr("connection-open", "aria-expanded", "false")
		return
	}
	view.Attr("connection-open", "aria-expanded", boolAttribute(c.open))
	view.Attr("connection-panel", "aria-busy", boolAttribute(c.busy && c.passwordRequest == nil))
	for _, ref := range [...]string{"connection-close", "connection-add", "connection-form-close", "connection-form-cancel", "connection-save", "connection-cancel"} {
		view.Event(ref, htmlui.EventClick)
	}
	address, token, placeholder := c.form.WebSocket.Address, c.form.WebSocket.Token, "ws://host.com:8080/ws"
	if c.kind == connectionTCP {
		address, token, placeholder = c.form.TCP.Address, c.form.TCP.Token, "tcp://host.com:8081"
	}
	view.Attr("connection-address", "placeholder", placeholder)
	for _, field := range [...]struct{ ref, value string }{
		{"connection-name", c.form.Name}, {"connection-host", c.form.SSH.Host}, {"connection-port", c.port},
		{"connection-identity", c.form.SSH.IdentityFile}, {"connection-directory", c.form.Directory},
		{"connection-address", address}, {"connection-token", token},
	} {
		view.Event(field.ref, htmlui.EventInput)
		view.Attr(field.ref, "value", field.value)
	}
	view.Event("connection-type", htmlui.EventChange)
	view.Event("connection-toggle-options", htmlui.EventClick)
	view.Attr("connection-toggle-options", "aria-expanded", boolAttribute(c.optionsExpanded))
	arrow := "icons/chevron-right.svg"
	if c.optionsExpanded {
		arrow = "icons/chevron-down.svg"
	}
	view.Attr("connection-options-icon", "src", model.themedIcon(arrow, "icon.foreground"))
	setPanelVisible(view, "connection-options", c.optionsExpanded)
	nameLabel := model.tr("显示名称")
	direct := c.kind != connectionSSH
	if direct {
		nameLabel = model.tr("显示名称（可选）")
	}
	view.Text("connection-name-label", nameLabel)
	for _, field := range [...]struct {
		ref  string
		show bool
	}{
		{"connection-ssh-fields", !direct}, {"connection-direct-fields", direct},
		{"connection-identity-fields", !direct},
	} {
		if field.show {
			view.RemoveAttr(field.ref, "hidden")
		} else {
			view.Attr(field.ref, "hidden", "")
		}
	}
	if c.typeOptions[0].Tag == "" {
		c.typeOptions = [3]htmlui.VNode{
			appearanceOption(1, "ssh", "SSH", false),
			appearanceOption(2, "websocket", model.tr("WebSocket 直连"), false),
			appearanceOption(3, "tcp", model.tr("TCP 直连"), false),
		}
	}
	for i := range c.typeOptions {
		option := &c.typeOptions[i]
		option.Attributes = option.Attributes[:1]
		if connectionKind(i) == c.kind {
			option.Attributes = append(option.Attributes, htmlui.VNodeAttribute{Name: "selected"})
		}
	}
	options := c.typeOptions[:]
	if runtime.GOOS == "js" {
		options = options[connectionWebSocket : connectionWebSocket+1]
	}
	view.Keyed("connection-type", options)
	if c.formOpen && !c.vaultPrompt {
		view.RemoveAttr("connection-form", "hidden")
		title := model.tr("添加远程连接")
		if c.edit >= 0 {
			title = model.tr("编辑远程连接")
		}
		view.Text("connection-form-title", title)
	} else {
		view.Attr("connection-form", "hidden", "")
	}
	if c.busy {
		view.Attr("connection-add", "disabled", "")
		view.Attr("connection-save", "disabled", "")
		view.RemoveAttr("connection-cancel", "hidden")
	} else {
		view.RemoveAttr("connection-add", "disabled")
		view.RemoveAttr("connection-save", "disabled")
		view.Attr("connection-cancel", "hidden", "")
	}
	for index := range c.profiles {
		profile := c.profiles[index]
		view.AppendComponentChild("connection-list", componentKey(profile.Name+"\x00"+profile.Address()), definition,
			pencodeConnectionProps{Model: model, Profile: profile, Index: index}, pencodeConnectionState{})
	}
	if len(c.profiles) == 0 {
		view.Attr("connection-list", "hidden", "")
		view.RemoveAttr("connection-empty", "hidden")
	} else {
		view.RemoveAttr("connection-list", "hidden")
		view.Attr("connection-empty", "hidden", "")
	}
}

func (s *Session) watchRemoteLink(link *pencodeRemoteLink, wake func()) {
	ctx, cancel := context.WithCancel(context.Background())
	link.watchCancel = cancel
	backend := link.backend
	go func() {
		select {
		case <-ctx.Done():
		case <-backend.Done():
			if wake != nil {
				wake()
			}
		}
	}()
}

func (model *workspaceModel) clearConnectionPassword() {
	c := model.session.connection
	c.password, c.passwordRequest, c.passwordFocus = "", nil, false
	c.vaultPrompt = false
	c.vaultRecent = nil
	model.clearPasswordControl()
	for view := range model.session.views {
		if view.model != model {
			view.model.clearPasswordControl()
		}
	}
}

func (model *workspaceModel) disconnectRemote(profile connection.Profile) {
	c := model.session.connection
	link := c.links[profile.Endpoint()]
	if link == nil {
		return
	}
	if link.watchCancel != nil {
		link.watchCancel()
		link.watchCancel = nil
	}
	link.lostHandled = true
	if link.backend == model.session.backend {
		if c.watchCancel != nil {
			c.watchCancel()
			c.watchCancel = nil
		}
		model.retireConnection(true)
		c.lostHandled = true
	} else if link.backend != nil {
		_ = link.backend.Close()
		model.session.closeSettingsWriter(link.backend)
	}
	c.setMessage(model.tr("远程服务已断开"), false)
}

// Opening a project starts with a directory choice on the connected device.
func (model *workspaceModel) openRemoteProject(profile connection.Profile) {
	c := model.session.connection
	if !model.connectionConnected(profile) {
		return
	}
	c.picker.stop()
	c.picker = pencodeProjectPicker{profile: profile, open: true, connectionOpen: c.open}
	c.open, c.formOpen, c.menu = true, false, -1
	directory := profile.Directory
	if directory == "" {
		directory = "~"
	}
	c.picker.input = directory
	model.browseProjectDirectory(directory)
}

func (c *pencodeConnection) requestAuthentication(ctx context.Context, message remote.AuthenticationPrompt, wake func()) (string, error) {
	request := &pencodeAuthenticationRequest{prompt: message, answer: make(chan string, 1), ctx: ctx}
	select {
	case c.passwords <- request:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if wake != nil {
		wake()
	}
	select {
	case value := <-request.answer:
		return value, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (model *workspaceModel) focusConnectionPassword(world *module.Content) {
	if model.session == nil || model.session.connection == nil {
		return
	}
	c := model.session.connection
	if !c.passwordFocus || c.passwordRequest == nil || world == nil {
		return
	}
	if c.passwordRequest.prompt.Confirm {
		if field, ok := world.HTMLControl(model.surface, "connection-password-cancel"); ok && world.Focus(field) {
			c.passwordFocus = false
		}
		return
	}
	field, ok := world.HTMLControl(model.surface, "connection-password")
	if !ok {
		return
	}
	if !world.Has[ui.TextField](field) {
		if err := world.SyncHTML(); err != nil {
			return
		}
		field, ok = world.HTMLControl(model.surface, "connection-password")
		if !ok || !world.Has[ui.TextField](field) {
			return
		}
	}
	if world.Focus(field) {
		c.passwordFocus = false
	}
}

func (model *workspaceModel) clearPasswordControl() {
	if model.fontResources != nil {
		if field, ok := model.fontResources.HTMLControl(model.surface, "connection-password"); ok {
			model.fontResources.SetControlValue(field, "")
		}
	}
}
