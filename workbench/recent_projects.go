package workbench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/html/markup"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/connection"
	"github.com/pencode-labs/pencode/internal/localstate"
	"github.com/pencode-labs/pencode/protocol"
)

const pencodeRecentProjectLimit = 10

type pencodeRecentProject struct {
	Path                                string `json:"path"`
	Name                                string `json:"name"`
	key, description, displayPath, host string
	Profile                             connection.Profile `json:"profile"`
}

func (p pencodeRecentProject) same(other pencodeRecentProject) bool {
	return p.Path == other.Path && p.Profile.SameHost(other.Profile)
}

func (p *pencodeRecentProject) icon() string {
	if p.Profile.Remote() {
		return "icons/remote.svg"
	}
	return "icons/folder-opened.svg"
}

func (p *pencodeRecentProject) prepare() {
	if !p.Profile.Remote() {
		p.Profile = connection.Profile{}
	}
	if p.Name == "" {
		p.Name = filepath.Base(p.Path)
	}
	p.key, p.description, p.displayPath, p.host = p.Profile.Namespace()+p.Path, p.Path, p.Path, ""
	if p.Profile.Remote() {
		p.host = p.Profile.Label()
		p.description = p.host + " · " + p.Path
	} else if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rest, ok := strings.CutPrefix(p.Path, home); ok && (rest == "" || os.IsPathSeparator(rest[0])) {
			p.displayPath = "~" + rest
		}
	}
}

// RecentProjects is shared by the window sessions on the application's UI thread.
type RecentProjects struct {
	sessions map[*Session]struct{}
	file     string
	entries  [pencodeRecentProjectLimit]pencodeRecentProject
	count    int
	dirty    bool
}

// LoadRecentProjects reads the history from the application's configuration directory.
func LoadRecentProjects(directory string) *RecentProjects {
	h := &RecentProjects{sessions: make(map[*Session]struct{})}
	if directory == "" {
		return h
	}
	file := filepath.Join(directory, "recent-projects.json")
	data, err := localstate.Read(file)
	var entries []pencodeRecentProject
	if err == nil && json.Unmarshal(data, &entries) == nil {
		// Replay oldest first to retain the most recent unique projects.
		for i := len(entries) - 1; i >= 0; i-- {
			if entries[i].Path != "" {
				entries[i].prepare()
				h.remember(entries[i])
			}
		}
	}
	h.file = file
	return h
}

func (h *RecentProjects) remember(entry pencodeRecentProject) error {
	index := 0
	for index < h.count && !h.entries[index].same(entry) {
		index++
	}
	if index == 0 && h.count != 0 && h.entries[0] == entry && !h.dirty {
		return nil
	}
	if index == h.count {
		index = min(index, len(h.entries)-1)
		h.count = min(h.count+1, len(h.entries))
	}
	copy(h.entries[1:index+1], h.entries[:index])
	h.entries[0] = entry
	return h.commit()
}

func (h *RecentProjects) remove(entry pencodeRecentProject) error {
	for i := range h.count {
		if h.entries[i].same(entry) {
			copy(h.entries[i:h.count-1], h.entries[i+1:h.count])
			h.count--
			h.entries[h.count] = pencodeRecentProject{}
			return h.commit()
		}
	}
	return nil
}

func (h *RecentProjects) commit() error {
	for s := range h.sessions {
		active := s.active
		if active == nil {
			continue
		}
		m := active.model
		if active.screen == pencodeLauncher {
			m.recentFilter.index, m.recentFilter.count = 0, 0
		}
		menu := &m.projectMenu
		if menu.open && menu.recentStyle != "" {
			// Indices refer to the old list. Return focus to the submenu trigger.
			if menu.recentIndex >= 0 {
				menu.recentIndex, menu.focus = -1, true
			}
		} else if active.screen != pencodeLauncher {
			continue
		}
		markPencodeRootDirtyByModel(m.fontResources, m)
	}
	if h.file == "" {
		return nil
	}
	h.dirty = true
	data, err := json.Marshal(h.entries[:h.count])
	if err != nil {
		return err
	}
	err = localstate.Write(h.file, data)
	h.dirty = err != nil
	return err
}

func (m *workspaceModel) rememberRecentProject(workspace protocol.Workspace) {
	if m.session == nil || m.session.recentProjects == nil {
		return
	}
	if saved := m.session.windowProject(workspace.Path); saved != nil && saved.Loose {
		return
	}
	entry := pencodeRecentProject{Path: workspace.Path, Name: workspace.Name}
	if c := m.session.connection; c != nil {
		entry.Profile = c.workspaceProfile
		if runtime.GOOS == "js" {
			entry.Profile = entry.Profile.WithoutTokens()
		}
	}
	entry.prepare()
	if err := m.session.recentProjects.remember(entry); err != nil {
		m.logOutput("pencode", "[ERROR] "+m.tr("保存最近打开的项目失败：")+err.Error())
	}
}

var recentProjectRefs = func() (refs [pencodeRecentProjectLimit]struct{ open, remove string }) {
	for i := range refs {
		refs[i].open = "recent-open:" + strconv.Itoa(i)
		refs[i].remove = "recent-remove:" + strconv.Itoa(i)
	}
	return refs
}()

type pencodeRecentProjectProps struct {
	Model       *workspaceModel
	Theme       *pencodeTheme
	RemoveTitle string
	Entry       pencodeRecentProject
	Index       int
	Active      bool
}

func newRecentProjectDefinition(content *module.Content) (*htmlui.Definition[pencodeRecentProjectProps, struct{}], error) {
	template, err := htmlui.BuildTemplate(func(b *markup.Builder) {
		b.Open("div", "data-ref", "row", "class", "pencode-recent-row", "role", "listitem")
		b.Open("button", "data-ref", "open", "class", "pencode-recent-open", "type", "button")
		b.Element("img", "data-ref", "icon", "src", "icons/folder-opened.svg", "alt", "")
		b.Open("span", "class", "pencode-recent-copy")
		b.Element("span", "data-ref", "name", "class", "pencode-recent-name")
		b.Element("span", "data-ref", "path", "class", "pencode-recent-path")
		b.End()
		b.Element("span", "data-ref", "host", "class", "pencode-recent-host")
		b.End()
		b.Open("button", "data-ref", "remove", "class", "pencode-icon-button", "type", "button", "title", "从最近打开中移除")
		b.Element("img", "data-ref", "remove-icon", "class", "pencode-close-icon", "src", "icons/close.svg", "alt", "")
		b.End()
		b.End()
	})
	if err != nil {
		return nil, err
	}
	return content.Define[pencodeRecentProjectProps, struct{}](
		template, "",
		module.ContentBehavior[pencodeRecentProjectProps, struct{}]{
			Render: func(c module.ContentRenderContext[pencodeRecentProjectProps, struct{}], view *htmlui.View) {
				m, entry := c.Props.Model, c.Props.Entry
				refs := recentProjectRefs[c.Props.Index]
				view.Attr("open", "id", refs.open)
				view.Attr("remove", "id", refs.remove)
				if c.Props.Active {
					view.Attr("row", "class", "pencode-recent-row active")
				} else {
					view.Attr("row", "class", "pencode-recent-row")
				}
				view.Text("name", entry.Name)
				view.Text("path", entry.displayPath)
				view.Text("host", entry.host)
				setPanelVisible(view, "host", entry.host != "")
				view.Attr("open", "title", entry.description)
				view.Attr("remove", "aria-label", c.Props.RemoveTitle)
				view.Attr("remove", "aria-description", entry.Name)
				view.Attr("remove", "title", c.Props.RemoveTitle)
				view.Attr("icon", "src", m.themedIcon(entry.icon(), "icon.foreground"))
				view.Attr("remove-icon", "src", m.themedIcon("icons/close.svg", "icon.foreground"))
				view.Event("open", htmlui.EventClick)
				view.Event("remove", htmlui.EventClick)
			},
			HandleEvent: func(c *module.ContentEventContext[pencodeRecentProjectProps, struct{}]) {
				m, entry := c.Props.Model, c.Props.Entry
				switch c.Ref {
				case "open":
					m.openRecentProject(entry)
				case "remove":
					if err := m.session.recentProjects.remove(entry); err != nil {
						m.status = m.tr("保存最近打开的项目失败：") + err.Error()
					} else {
						m.status = ""
					}
				}
				markPencodeRootDirtyByModel(c.World, m)
			},
		})
}

type recentProjectFilter struct {
	query               string
	index, count        int // Position and length in the filtered list.
	current             int // Corresponding position in the shared history.
	open, focus, reveal bool
}

func (m *workspaceModel) renderLauncher(view *htmlui.View, definition *htmlui.Definition[pencodeRecentProjectProps, struct{}]) {
	for _, ref := range [...]string{"open-project", "launcher-connect", "launcher-window", "launcher-extensions", "launcher-settings", "recent-search", "recent-cancel"} {
		view.Event(ref, htmlui.EventClick)
	}
	setPanelVisible(view, "launcher-connect", m.session.connection != nil)
	setPanelVisible(view, "launcher-window", m.session.openWindow != nil)
	for _, hint := range [...]struct {
		ref    string
		action pencodeShortcutAction
	}{
		{"launcher-folder-key", pencodeShortcutOpenFolder},
		{"launcher-window-key", pencodeShortcutNewWindow},
		{"launcher-settings-key", pencodeShortcutSettings},
	} {
		view.Text(hint.ref, m.shortcutLabels[hint.action])
		setPanelVisible(view, hint.ref, m.settings.Bindings[pencodeShortcutDefinitions[hint.action].id].Key != 0)
	}
	f := &m.recentFilter
	entries := m.projectMenuRecentEntries()
	setPanelVisible(view, "recent-heading", !f.open)
	setPanelVisible(view, "recent-search", len(entries) != 0)
	setPanelVisible(view, "recent-filter", f.open)
	view.Event("recent-query", htmlui.EventInput)
	view.Attr("recent-query", "value", f.query)
	query := strings.TrimSpace(f.query)
	removeTitle := m.tr("从最近打开中移除")
	f.count = 0
	for i := range entries {
		entry := &entries[i]
		if query != "" && !pencodeContainsFold(entry.Name, query) && !pencodeContainsFold(entry.description, query) &&
			(entry.displayPath == entry.Path || !pencodeContainsFold(entry.displayPath, query)) {
			continue
		}
		active := f.open && f.count == f.index
		if active {
			f.current = i
		}
		view.AppendComponentChild("recent-projects", componentKey(entry.key), definition, pencodeRecentProjectProps{
			Model: m, Theme: m.workbenchTheme, RemoveTitle: removeTitle, Entry: *entry, Index: i, Active: active,
		}, struct{}{})
		f.count++
	}
	setPanelVisible(view, "recent-projects-empty", f.count == 0)
	if f.count == 0 {
		message := "暂无最近打开的项目"
		if len(entries) != 0 {
			message = "没有匹配的项目"
		}
		view.Text("recent-projects-empty", m.tr(message))
	}
	if f.open && f.count > 0 {
		view.Attr("recent-query", "aria-activedescendant", recentProjectRefs[f.current].open)
	} else {
		view.RemoveAttr("recent-query", "aria-activedescendant")
	}
}

func (m *workspaceModel) focusRecentFilter(world *module.Content) {
	f := &m.recentFilter
	if f.focus {
		ref := "recent-search"
		if f.open {
			ref = "recent-query"
		} else if f.count == 0 {
			ref = "open-project"
		}
		if control, ok := world.HTMLControl(m.surface, ref); ok && (!f.open || world.Has[ui.TextField](control)) && world.Focus(control) {
			if f.open {
				// A hidden native input retains the text from its previous session.
				world.SetControlValue(control, f.query)
			}
			f.focus = false
		}
	}
	if f.reveal {
		m.revealMenuItem(world, "launcher", recentProjectRefs[f.current].open)
		f.reveal = false
	}
}

func (m *workspaceModel) recentFilterKeys(world *module.Content, state *input.State) bool {
	if !pencodeControlFocused(world, m.surface, "recent-query") {
		return false
	}
	f := &m.recentFilter
	switch {
	case m.uiKey(state, input.KeyEscape):
		*f = recentProjectFilter{focus: true}
	case f.count == 0:
		return false
	case m.uiKey(state, input.KeyEnter):
		m.openRecentProject(m.session.recentProjects.entries[f.current])
	case m.uiKey(state, input.KeyUp):
		f.index, f.reveal = (f.index+f.count-1)%f.count, true
	case m.uiKey(state, input.KeyDown):
		f.index, f.reveal = (f.index+1)%f.count, true
	default:
		return false
	}
	return true
}

func (m *workspaceModel) openRecentProject(entry pencodeRecentProject) {
	if m.focusOpenProject(entry.Profile, entry.Path) {
		return
	}
	c := m.session.connection
	if entry.Profile.Remote() && c != nil {
		if m.requestBrowserUnlock() {
			c.vaultRecent = &entry
			return
		}
		entry.Profile = c.savedProfile(entry.Profile)
	}
	if m.needsProjectWindow(entry.Profile) {
		if entry.Profile.Remote() {
			entry.Profile.Directory = entry.Path
			m.setWindowOpenError(m.session.openWindowWithProfile(nil, entry.Profile))
		} else {
			m.setWindowOpenError(m.session.OpenWindow([]string{entry.Path}))
		}
		return
	}
	if c != nil && c.busy {
		m.status = m.tr("正在连接，请稍后打开项目")
		return
	}
	if entry.Profile.Remote() {
		if c == nil {
			m.status = m.tr("远程连接不可用")
			return
		}
		if c.workspaceProfile.SameHost(entry.Profile) && m.backendConnected() {
			if err := m.loadProject(entry.Path); err != nil {
				m.status = err.Error()
			}
		} else if m.connectionConnected(entry.Profile) {
			m.openRecentRemoteProject(entry.Profile, entry.Path)
		} else {
			c.open = true
			m.beginConnection(entry.Profile, false)
			if c.busy {
				c.recentProject = entry.Path
			}
		}
		return
	}
	if err := m.loadProject(entry.Path); err != nil {
		m.status = err.Error()
	}
}

func (c *pencodeConnection) savedProfile(requested connection.Profile) connection.Profile {
	for _, profile := range c.profiles {
		if profile.SameHost(requested) {
			return profile
		}
	}
	return requested
}

func (m *workspaceModel) openRecentRemoteProject(profile connection.Profile, directory string) {
	c := m.session.connection
	if m.backend == c.links[profile.Endpoint()].backend {
		if err := m.loadProject(directory); err != nil {
			m.status = err.Error()
		}
		return
	}
	profile.Directory = directory
	m.openRemoteProject(profile)
	c.picker.autoOpen = true
}
