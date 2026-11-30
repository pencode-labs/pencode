package workbench

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/onix-engine/onix/html/markup"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/connection"
)

type pencodePortsIdentity struct {
	directory string
	target    connection.Endpoint
}
type pencodePortUI struct {
	owner                                     pencodePortsIdentity
	selected, message                         string
	mode, editKey, value                      string
	resume                                    pencodePortsState
	rows                                      []pencodePortRow
	revision, nextCommand, pending, completed uint64
	failed                                    bool
	owned, resumeReady                        bool
	focus                                     bool
}
type pencodePortProps struct {
	Model          *workspaceModel
	Theme          *pencodeTheme
	Editing, Value string
	Row            pencodePortRow
	Rename, Stop   pencodeKeybinding
	Selected       bool
	Pending        bool
}

func newPortDefinition(content *module.Content) (*htmlui.Definition[pencodePortProps, struct{}], error) {
	template, err := htmlui.BuildTemplate(func(b *markup.Builder) {
		b.Open("div", "data-ref", "row", "class", "pencode-port-row", "role", "row")
		b.Open("div", "class", "pencode-port-cell pencode-port-number", "role", "cell")
		b.Element("span", "data-ref", "dot", "class", "pencode-port-dot")
		b.Element("button", "data-ref", "select", "class", "pencode-port-name", "type", "button")
		b.Element("input", "data-ref", "label-input", "class", "pencode-port-input", "type", "text", "aria-label", "端口标签", "autocomplete", "off", "spellcheck", "false", "hidden", "")
		b.Open("span", "class", "pencode-port-row-actions")
		b.Open("button", "data-ref", "label", "class", "pencode-icon-button", "type", "button", "title", "设置端口标签 (F2)", "aria-label", "设置端口标签")
		b.Element("img", "data-ref", "label-icon", "alt", "")
		b.End()
		b.End()
		b.End()
		b.Open("div", "class", "pencode-port-cell pencode-port-address", "role", "cell")
		b.Element("button", "data-ref", "address", "class", "pencode-port-link", "type", "button")
		b.Element("input", "data-ref", "local-input", "class", "pencode-port-input", "type", "text", "aria-label", "本地端口", "autocomplete", "off", "spellcheck", "false", "hidden", "")
		b.Open("span", "class", "pencode-port-row-actions")
		b.Open("button", "data-ref", "local", "class", "pencode-icon-button", "type", "button", "title", "更改本地端口", "aria-label", "更改本地端口")
		b.Element("img", "data-ref", "local-icon", "alt", "")
		b.End()
		b.Open("button", "data-ref", "open", "class", "pencode-icon-button", "type", "button", "title", "在浏览器中打开", "aria-label", "在浏览器中打开")
		b.Element("img", "data-ref", "open-icon", "alt", "")
		b.End()
		b.Open("button", "data-ref", "copy", "class", "pencode-icon-button", "type", "button", "title", "复制本地地址", "aria-label", "复制本地地址")
		b.Element("img", "data-ref", "copy-icon", "alt", "")
		b.End()
		b.End()
		b.End()
		b.Open("div", "class", "pencode-port-cell pencode-port-protocol", "role", "cell")
		b.Element("button", "data-ref", "protocol", "class", "pencode-port-toggle", "type", "button", "aria-label", "切换端口协议")
		b.End()
		b.Element("span", "data-ref", "process", "class", "pencode-port-cell pencode-port-process", "role", "cell")
		b.Open("div", "class", "pencode-port-cell pencode-port-visibility", "role", "cell")
		b.Element("button", "data-ref", "visibility", "class", "pencode-port-toggle", "type", "button", "title", "切换本机 / 局域网可见性", "aria-label", "切换端口可见性")
		b.End()
		b.Open("div", "class", "pencode-port-cell pencode-port-origin", "role", "cell")
		b.Element("span", "data-ref", "source", "class", "pencode-port-source")
		b.Open("span", "class", "pencode-port-row-actions")
		b.Open("button", "data-ref", "stop", "class", "pencode-icon-button", "type", "button", "title", "停止转发端口 (Delete)", "aria-label", "停止转发端口")
		b.Element("img", "data-ref", "stop-icon", "alt", "")
		b.End()
		b.End()
		b.End()
		b.End()
	})
	if err != nil {
		return nil, err
	}
	return content.Define[pencodePortProps, struct{}](template, "", module.ContentBehavior[pencodePortProps, struct{}]{Render: renderPortRow, HandleEvent: handlePortRowEvent})
}

func renderPortRow(c module.ContentRenderContext[pencodePortProps, struct{}], view *htmlui.View) {
	p, row := c.Props, c.Props.Row
	for _, label := range [...]struct{ ref, source string }{
		{"label-input", "端口标签"}, {"label", "设置端口标签"}, {"local-input", "本地端口"},
		{"local", "更改本地端口"}, {"open", "在浏览器中打开"}, {"copy", "复制本地地址"},
		{"protocol", "切换端口协议"}, {"visibility", "切换端口可见性"}, {"stop", "停止转发端口"},
	} {
		view.Attr(label.ref, "aria-label", p.Model.tr(label.source))
		view.Attr(label.ref, "title", p.Model.tr(label.source))
	}

	view.Attr("label", "title", p.Model.shortcutTitle("设置端口标签", "ports-rename"))
	view.Attr("stop", "title", p.Model.shortcutTitle("停止转发端口", "ports-stop"))
	ref := portRowRef(row)
	class := "pencode-port-row"
	if p.Selected {
		class += " selected"
	}
	if row.failed {
		class += " failed"
	}
	view.Attr("row", "class", class)
	view.Attr("row", "id", ref+"-row")
	view.Attr("row", "aria-selected", boolAttribute(p.Selected))
	view.Attr("row", "title", row.status)
	view.Event("row", htmlui.EventClick)
	view.Text("select", row.remote)
	view.Text("address", row.local)
	view.Attr("address", "title", row.url)
	view.Text("process", row.process)
	view.Attr("process", "title", row.process)
	protocol, hint := "HTTP", "点击切换为 HTTPS"
	if row.protocol == "https" {
		protocol, hint = "HTTPS", "点击切换为 HTTP"
	}
	view.Text("protocol", protocol)
	view.Attr("protocol", "title", p.Model.tr(hint))
	view.Text("visibility", p.Model.tr(row.visibility))
	view.Text("source", p.Model.tr(row.source))
	view.Attr("source", "id", "ports-source:"+row.key)
	view.Attr("source", "title", p.Model.tr(row.source))
	view.Attr("select", "id", ref)
	view.Attr("select", "title", row.key)
	for _, action := range [...]string{"open", "copy", "stop", "label", "local", "protocol", "visibility", "address"} {
		view.Attr(action, "id", "ports-"+action+":"+row.key)
		view.Event(action, htmlui.EventClick)
	}
	view.Event("select", htmlui.EventClick)
	for _, pair := range [...][2]string{{"label-icon", "edit"}, {"local-icon", "edit"}, {"open-icon", "globe"}, {"copy-icon", "copy"}, {"stop-icon", "close"}} {
		view.Attr(pair[0], "src", p.Model.themedIcon("icons/"+pair[1]+".svg", "icon.foreground"))
	}
	for _, mode := range [...]string{"label", "local"} {
		editing := p.Editing == mode
		field := mode + "-input"
		setPanelVisible(view, field, editing)
		view.Attr(field, "id", "ports-"+mode+"-input:"+row.key)
		if editing {
			placeholder := row.remote
			if mode == "local" {
				_, placeholder, _ = strings.Cut(row.local, ":")
			}
			view.Attr(field, "placeholder", placeholder)
			view.Attr(field, "value", p.Value)
			view.Event(field, htmlui.EventInput)
			setContextMenuEnabled(view, field, !p.Pending)
		}
	}
	setPanelVisible(view, "select", p.Editing != "label")
	setPanelVisible(view, "address", p.Editing != "local")
	setContextMenuEnabled(view, "open", row.url != "")
	setContextMenuEnabled(view, "copy", row.url != "")
	setContextMenuEnabled(view, "protocol", !p.Pending)
	setContextMenuEnabled(view, "visibility", !p.Pending)
}

func portRowRef(row pencodePortRow) string { return "ports-row:" + row.key }

func handlePortRowEvent(c *module.ContentEventContext[pencodePortProps, struct{}]) {
	m, row := c.Props.Model, c.Props.Row
	u := &m.portUI
	u.selected = row.key
	switch c.Ref {
	case "row":
		u.focus = true
	case "label-input", "local-input":
		u.value = c.Event.Value
	case "select":
	case "protocol":
		protocol := "https"
		if row.protocol == "https" {
			protocol = "http"
		}
		m.sendPortCommand(pencodePortCommand{op: "protocol", key: row.key, value: protocol})
	case "visibility":
		m.sendPortCommand(pencodePortCommand{op: "visibility", key: row.key})
	case "address", "open":
		m.sendPortCommand(pencodePortCommand{op: "open", key: row.key})
	case "copy":
		m.copyPortAddress(c.World, row)
	case "label", "local":
		m.editPort(c.Ref, row)
	case "stop":
		m.sendPortCommand(pencodePortCommand{op: "stop", key: row.key})
	}
	markPencodeRootDirtyByModel(c.World, m)
}

func (m *workspaceModel) remoteWorkspace() bool {
	return m.session != nil && m.session.connection != nil && m.session.connection.workspaceProfile.Remote()
}

func (m *workspaceModel) closePorts() {
	if m.ports != nil {
		m.ports.cancel()
		<-m.ports.done
		m.ports.mu.Lock()
		m.portUI.resume = m.ports.state
		m.ports.mu.Unlock()
		m.portUI.resumeReady = true
		m.ports = nil
	}
	m.portUI.rows = m.portUI.rows[:0]
	m.portUI.revision, m.portUI.pending, m.portUI.completed = 0, 0, 0
}

func (m *workspaceModel) pollPorts() bool {
	u := &m.portUI
	if !m.remoteWorkspace() || !m.backendConnected() {
		changed := false
		if !m.remoteWorkspace() && m.bottom.active == pencodePanelPorts {
			m.bottom.active = pencodePanelClosed
			changed = true
		}
		if m.ports != nil {
			m.closePorts()
			changed = true
		}
		return changed
	}
	identity := pencodePortsIdentity{target: m.session.connection.workspaceProfile.Endpoint(), directory: m.projectPath}
	if m.ports == nil || m.ports.backend != m.backend || u.owner != identity {
		m.closePorts()
		if !u.owned || u.owner != identity {
			u.resumeReady = false
			u.mode, u.editKey, u.value, u.selected = "", "", "", ""
		}
		u.owner, u.owned = identity, true
		options := pencodePortsOptions{sshPort: identity.target.SSH.Port}
		if u.resumeReady {
			options.resume = &u.resume
		}
		u.message = ""
		m.ports = startPorts(m.backend, options, m.backgroundWake())
	}
	p := m.ports
	p.mu.Lock()
	defer p.mu.Unlock()
	if u.revision == p.revision {
		return false
	}
	u.revision = p.revision
	u.rows = append(u.rows[:0], p.rows...)
	u.message, u.failed = p.message, p.failed
	if p.completed != u.completed {
		u.completed = p.completed
		if p.selected != "" {
			u.selected = p.selected
		}
		if u.pending == p.completed {
			u.pending = 0
			if !p.failed {
				u.mode, u.value, u.editKey = "", "", ""
			}
			u.focus = true
		}
	}
	if u.selected != "" && m.portRow(u.selected) == nil {
		u.selected = ""
	}
	return true
}

func (m *workspaceModel) portRow(key string) *pencodePortRow {
	for i := range m.portUI.rows {
		if m.portUI.rows[i].key == key {
			return &m.portUI.rows[i]
		}
	}
	return nil
}

func (m *workspaceModel) sendPortCommand(command pencodePortCommand) bool {
	u := &m.portUI
	if u.pending != 0 {
		u.message, u.failed = m.tr("端口操作正在进行，请稍后重试"), true
		return false
	}
	if m.ports == nil {
		u.message, u.failed = m.tr("远程连接不可用，请等待连接恢复"), true
		return false
	}
	u.nextCommand++
	command.id = u.nextCommand
	select {
	case m.ports.commands <- command:
		u.message, u.failed = "", false
		return true
	default:
		u.message, u.failed = m.tr("端口操作正在进行，请稍后重试"), true
		return false
	}
}

func (m *workspaceModel) editPort(mode string, row pencodePortRow) {
	u := &m.portUI
	u.mode, u.editKey, u.selected, u.focus, u.message, u.failed = mode, row.key, row.key, true, "", false
	switch mode {
	case "label":
		u.value = row.label
	case "local":
		u.value = strconv.Itoa(int(row.localPort))
	case "new":
		u.value = ""
	}
}

func (m *workspaceModel) commitPortEdit() {
	u := &m.portUI
	if u.pending != 0 {
		return
	}
	command := pencodePortCommand{key: u.editKey, op: u.mode, value: strings.TrimSpace(u.value)}
	switch u.mode {
	case "new":
		port, err := parsePortAddress(u.value)
		if err != nil {
			u.message, u.failed = err.Error(), true
			return
		}
		command.op, command.remote, command.local = "add", port, port.Number
	case "local":
		number, err := strconv.ParseUint(command.value, 10, 16)
		if err != nil {
			u.message, u.failed = m.tr("本地端口必须在 0–65535 之间，0 表示自动分配"), true
			return
		}
		command.local = uint16(number)
	case "label":
		if utf8.RuneCountInString(command.value) > 64 {
			u.message, u.failed = m.tr("端口标签最多 64 个字符"), true
			return
		}
	default:
		return
	}
	if m.sendPortCommand(command) {
		u.pending = u.nextCommand
	}
}

func (m *workspaceModel) copyPortAddress(world *module.Content, row pencodePortRow) {
	u := &m.portUI
	state, _ := world.Resource[*input.State]()
	state.SetClipboardText(row.url, func(ok bool) {
		if ok {
			u.message, u.failed = m.tr("已复制 ")+row.url, false
		} else {
			u.message, u.failed = m.tr("无法复制本地地址"), true
		}
		markPencodeRootDirtyByModel(world, m)
	})
}

func (m *workspaceModel) portEvent(ref, value string) bool {
	u := &m.portUI
	switch ref {
	case "status-ports":
		if !m.remoteWorkspace() {
			return true
		}
		if m.bottom.active == pencodePanelPorts {
			m.bottom.active = pencodePanelClosed
		} else {
			m.bottom.active = pencodePanelPorts
		}
	case "ports-new":
		m.editPort("new", pencodePortRow{})
	case "ports-input":
		u.value = value
	case "ports-confirm":
		m.commitPortEdit()
	case "ports-cancel":
		u.mode, u.value, u.editKey, u.message = "", "", "", ""
		u.pending = 0
		u.focus = true
	case "ports-refresh":
		m.sendPortCommand(pencodePortCommand{op: "refresh"})
	default:
		return false
	}
	return true
}

func (m *workspaceModel) focusPorts(world *module.Content) {
	u := &m.portUI
	if !u.focus || m.bottom.active != pencodePanelPorts {
		return
	}
	ref := "ports-input"
	if u.mode == "" {
		ref = "ports-new"
		if u.selected != "" {
			ref = "ports-row:" + u.selected
		}
	} else if u.mode != "new" {
		ref = "ports-" + u.mode + "-input:" + u.editKey
	}
	if control, ok := world.HTMLControl(m.surface, ref); ok {
		world.Focus(control)
		if field := world.Mut[engineui.TextField](control); u.mode != "" && field != nil {
			field.Caret, field.Anchor = utf8.RuneCountInString(field.Value), 0
		}
		u.focus = false
	}
}

func (m *workspaceModel) renderPorts(view *htmlui.View, definition *htmlui.Definition[pencodePortProps, struct{}]) {
	u := &m.portUI
	active := m.remoteWorkspace() && m.bottom.active == pencodePanelPorts
	setPanelVisible(view, "status-ports", m.remoteWorkspace())
	setPanelVisible(view, "ports-pane", active)
	setPanelVisible(view, "ports-tools", active)
	view.Attr("status-ports", "aria-expanded", boolAttribute(active))
	view.Event("status-ports", htmlui.EventClick)
	if !active {
		return
	}
	view.Attr("bottom-panel", "class", "pencode-bottom-panel pencode-ports-panel")
	paneClass := "pencode-ports-pane"
	if len(u.rows) == 0 && u.mode == "" {
		paneClass += " is-empty"
	}
	view.Attr("ports-pane", "class", paneClass)
	for _, ref := range [...]string{"ports-new", "ports-refresh", "ports-confirm", "ports-cancel"} {
		view.Event(ref, htmlui.EventClick)
	}
	for _, pair := range [...][2]string{{"ports-new-icon", "add"}, {"ports-refresh-icon", "refresh-cw"}, {"ports-confirm-icon", "check"}, {"ports-cancel-icon", "close"}} {
		view.Attr(pair[0], "src", m.themedIcon("icons/"+pair[1]+".svg", "icon.foreground"))
	}
	view.Attr("ports-input", "value", u.value)
	setContextMenuEnabled(view, "ports-input", u.pending == 0)
	view.Event("ports-input", htmlui.EventInput)
	setPanelVisible(view, "ports-new-input", u.mode == "new")
	setPanelVisible(view, "ports-footer", u.mode != "")
	setPanelVisible(view, "ports-table", len(u.rows) > 0)
	setPanelVisible(view, "ports-empty", len(u.rows) == 0 && u.mode != "new")
	setPanelVisible(view, "ports-edit-hint", u.mode != "")
	view.Text("ports-message", u.message)
	setPanelVisible(view, "ports-message", u.message != "")
	class := "pencode-ports-message"
	if u.failed {
		class += " error"
	}
	view.Attr("ports-message", "class", class)
	for _, row := range u.rows {
		mode, value := "", ""
		if row.key == u.editKey {
			mode, value = u.mode, u.value
		}
		view.AppendComponentChild("ports-list", row.id, definition, pencodePortProps{Model: m, Row: row, Rename: m.settings.Bindings["ports-rename"], Stop: m.settings.Bindings["ports-stop"], Selected: row.key == u.selected, Editing: mode, Value: value, Pending: u.pending != 0, Theme: m.workbenchTheme}, struct{}{})
	}
}
