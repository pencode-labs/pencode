package workbench

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/internal/remotelisten"
)

type listenerSettingsPage struct {
	ports      [2]string
	notice     string
	saved      remotelisten.Settings
	enabled    [2]bool
	editedPort [2]bool
}

func (p *listenerSettingsPage) load(settings remotelisten.Settings) {
	p.saved, p.editedPort = settings, [2]bool{}
	p.ports = [2]string{strconv.Itoa(int(settings.WebSocket.Port)), strconv.Itoa(int(settings.TCP.Port))}
	p.enabled = [2]bool{settings.WebSocket.Enabled, settings.TCP.Enabled}
}

func (p *listenerSettingsPage) editing() bool {
	return p.editedPort != [2]bool{} || p.enabled != [2]bool{p.saved.WebSocket.Enabled, p.saved.TCP.Enabled}
}

var listenerSettingsRefs = [...]struct{ port, enabled, status, name string }{
	{"remote-websocket-port", "remote-websocket-enabled", "remote-websocket-status", "WebSocket"},
	{"remote-tcp-port", "remote-tcp-enabled", "remote-tcp-status", "TCP"},
}

const allListenerSettings = -1

func (m *workspaceModel) renderListenerSettings(v *htmlui.View) {
	const nav = "settings-remote-nav"
	available := m.session != nil && m.session.remoteListeners != nil
	open := available && m.settingsToolPage == remoteListenerSettings
	setPanelVisible(v, nav, available)
	setPanelVisible(v, "settings-remote-pane", open)
	v.Event(nav, htmlui.EventClick)
	if !open {
		v.Attr(nav, "class", "pencode-settings-nav-item")
		v.RemoveAttr(nav, "aria-current")
		return
	}
	v.Text("settings-page-title", m.tr("远程"))
	v.Attr(nav, "class", "pencode-settings-nav-item active")
	v.Attr(nav, "aria-current", "page")
	v.Attr("settings-appearance-nav", "class", "pencode-settings-nav-item")
	v.RemoveAttr("settings-appearance-nav", "aria-current")
	setPanelVisible(v, "settings-appearance-pane", false)
	listeners := m.session.remoteListeners
	if m.listenerSettings == nil {
		m.listenerSettings = &listenerSettingsPage{}
	}
	p := m.listenerSettings
	if current := listeners.Settings(); p.saved != current && !p.editing() {
		p.load(current)
	}
	for kind, refs := range listenerSettingsRefs {
		v.Event(refs.port, htmlui.EventInput)
		v.Event(refs.port, htmlui.EventChange)
		v.Event(refs.enabled, htmlui.EventChange)
		v.Attr(refs.port, "value", p.ports[kind])
		if p.enabled[kind] {
			v.Attr(refs.enabled, "checked", "")
		} else {
			v.RemoveAttr(refs.enabled, "checked")
		}
		status := m.tr("已停止")
		active, err := listeners.Status(kind)
		if active {
			status = m.tr("监听中")
		} else if err != nil {
			status = fmt.Sprintf(m.tr("监听失败：%v"), err)
		}
		v.Text(refs.status, status)
	}
	loadErr := listeners.LoadError()
	setPanelVisible(v, "remote-listeners-load-error", loadErr != nil)
	if loadErr != nil {
		v.Text("remote-listeners-load-error", fmt.Sprintf(m.tr("读取监听设置失败：%v"), loadErr))
	}
	v.Event("remote-listeners-save", htmlui.EventClick)
	v.Event("remote-listeners-copy-token", htmlui.EventClick)
	setPanelVisible(v, "remote-listeners-notice", p.notice != "")
	v.Text("remote-listeners-notice", p.notice)
	if listeners.Token() == "" {
		v.Attr("remote-listeners-copy-token", "disabled", "")
	} else {
		v.RemoveAttr("remote-listeners-copy-token", "disabled")
	}
}

func (m *workspaceModel) handleListenerSettings(c *module.ContentEventContext[appProps, appState]) bool {
	p := m.listenerSettings
	if p == nil {
		return false
	}
	switch c.Ref {
	case "remote-listeners-save":
		m.saveListenerSettings(allListenerSettings)
		return true
	case "remote-listeners-copy-token":
		token := m.session.remoteListeners.Token()
		if token == "" {
			p.notice = ""
			m.settingsFeedback = m.tr("无法复制连接 Token")
			return true
		}
		world := c.World
		state, _ := world.Resource[*input.State]()
		state.SetClipboardText(token, func(ok bool) {
			if m.listenerSettings != p {
				return
			}
			if ok {
				p.notice, m.settingsFeedback = m.tr("已复制连接 Token"), ""
			} else {
				p.notice, m.settingsFeedback = "", m.tr("无法复制连接 Token")
			}
			markPencodeRootDirtyByModel(world, m)
		})
		return true
	}
	for kind, refs := range listenerSettingsRefs {
		switch c.Ref {
		case refs.port:
			p.ports[kind] = c.Event.Value
			p.editedPort[kind] = true
			if c.Event.Kind == htmlui.EventChange {
				m.saveListenerSettings(kind)
				return true
			}
		case refs.enabled:
			p.enabled[kind] = c.Event.Checked
		default:
			continue
		}
		p.notice, m.settingsFeedback = "", ""
		return true
	}
	return false
}

func (m *workspaceModel) saveListenerSettings(portOnly int) {
	p := m.listenerSettings
	listeners := m.session.remoteListeners
	current := listeners.Settings()
	settings := [2]remotelisten.ListenerSettings{current.WebSocket, current.TCP}
	original := [2]remotelisten.ListenerSettings{p.saved.WebSocket, p.saved.TCP}
	for kind, value := range p.ports {
		if portOnly != allListenerSettings && portOnly != kind {
			continue
		}
		port, err := strconv.ParseUint(strings.TrimSpace(value), 10, 16)
		if err != nil || port == 0 {
			m.settingsFeedback = fmt.Sprintf(m.tr("%s 监听端口必须在 1–65535 之间"), listenerSettingsRefs[kind].name)
			return
		}
		if uint16(port) != original[kind].Port {
			settings[kind].Port = uint16(port)
		}
		if portOnly == allListenerSettings && p.enabled[kind] != original[kind].Enabled {
			settings[kind].Enabled = p.enabled[kind]
		}
	}
	next := remotelisten.Settings{WebSocket: settings[remotelisten.WebSocket], TCP: settings[remotelisten.TCP]}
	if portOnly != allListenerSettings && next == current {
		p.editedPort[portOnly] = false
		return
	}
	if err := listeners.Apply(next); err != nil {
		m.settingsFeedback = fmt.Sprintf(m.tr("保存设置失败：%v"), m.tr(err.Error()))
		return
	}
	switch portOnly {
	case remotelisten.WebSocket:
		p.saved.WebSocket.Port = next.WebSocket.Port
		p.editedPort[portOnly] = false
	case remotelisten.TCP:
		p.saved.TCP.Port = next.TCP.Port
		p.editedPort[portOnly] = false
	default:
		p.load(next)
	}
	p.notice, m.settingsFeedback = m.tr("已保存监听设置"), ""
}
