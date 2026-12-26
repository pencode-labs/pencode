package workbench

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/internal/updater"
	"github.com/pencode-labs/pencode/internal/updater/download"
)

type pencodeUpdateResult struct {
	err     error
	release download.Release
	stage   string
}

func (r pencodeUpdateResult) discard() {
	if r.err == nil && r.stage != "" {
		_ = os.RemoveAll(r.stage)
	}
}

type updateProgress struct {
	done, total int64
}

type pencodeUpdates struct {
	cancel     context.CancelFunc
	results    chan pencodeUpdateResult
	progress   chan updateProgress
	release    download.Release
	root       string
	executable string
	version    string
	message    string
	stage      string
	percent    string
	fillStyle  string
	busy       bool
	cancelling bool
	requested  bool
	approved   bool
}

func (s *Session) initUpdates() {
	if s.updates != nil {
		return
	}
	u := &pencodeUpdates{version: "dev", message: "从 GitHub 发布页检查版本更新"}
	u.executable, _ = os.Executable()
	var err error
	u.root, u.version, err = updater.Installation(u.executable)
	if err != nil {
		u.message = err.Error()
	}
	s.updates = u
}

func (m *workspaceModel) handleUpdateEvent(ref string) bool {
	if ref != "update-action" {
		return false
	}
	if m.session == nil {
		return true
	}
	m.session.initUpdates()
	u := m.session.updates
	if u.busy {
		if u.release.URL != "" && !u.cancelling && u.cancel != nil {
			u.cancelling = true
			u.cancel()
			u.progress = nil
			u.percent, u.fillStyle = "", ""
			u.message = m.tr("正在取消…")
		}
		return true
	}
	if u.stage != "" {
		m.requestUpdateInstall()
		return true
	}
	if u.root == "" {
		m.settingsFeedback = m.tr("无法检查更新：请先安装支持自动更新的发行包")
		return true
	}
	m.settingsFeedback = ""
	check := u.release.URL == ""
	u.busy = true
	ctx := context.Background()
	var cancel context.CancelFunc
	if check {
		ctx, cancel = context.WithTimeout(ctx, 15*time.Minute)
		u.message = m.tr("正在检查 GitHub 发布页…")
	} else {
		ctx, cancel = context.WithCancel(ctx)
		u.message = m.tr("正在下载并校验更新包…")
		u.progress = make(chan updateProgress, 1)
	}
	u.results = make(chan pencodeUpdateResult, 1)
	u.cancel = cancel
	results, progress, wake := u.results, u.progress, m.backgroundWake()
	root, executable, version, release := u.root, u.executable, u.version, u.release
	go func() {
		defer cancel()
		c := download.NewClient()
		r := pencodeUpdateResult{}
		if check {
			r.release, r.err = c.Check(ctx, version)
		} else {
			r.release = release
			r.stage, r.err = c.Stage(ctx, root, executable, release, func(done, total int64) {
				// Only the latest sample matters if the window is idle or minimized.
				select {
				case <-progress:
				default:
				}
				progress <- updateProgress{done, total}
				if wake != nil {
					wake()
				}
			})
		}
		results <- r
		if wake != nil {
			wake()
		}
	}()
	return true
}

func (m *workspaceModel) pollUpdates() bool {
	if m.session == nil || m.session.updates == nil {
		return false
	}
	u := m.session.updates
	select {
	case r := <-u.results:
		u.busy, u.results, u.progress, u.cancel = false, nil, nil, nil
		u.percent, u.fillStyle = "", ""
		if u.cancelling {
			// The installer may have finished just before the cancel click.
			r.discard()
			u.cancelling = false
			u.message = m.tr("下载已取消")
			return true
		}
		if r.err != nil {
			u.message = m.tr("更新失败：") + r.err.Error()
			return true
		}
		u.release, u.stage = r.release, r.stage
		switch {
		case r.stage != "":
			u.message = m.tr("安装包已校验，安装完成后将自动重启 Pencode。")
		case r.release.Tag != "":
			u.message = m.tr("发现新版本：") + r.release.Tag
		default:
			u.message = m.tr("当前已是最新可用版本")
		}
		return true
	default:
	}
	select {
	case p := <-u.progress:
		done := storageBytes(uint64(p.done))
		if p.total > 0 {
			percent := int(min(100, p.done*100/p.total))
			u.percent = strconv.Itoa(percent)
			u.fillStyle = paneSizeStyle(u.fillStyle, "width:", percent, "%")
			u.message = u.percent + "% · " + done + " / " + storageBytes(uint64(p.total))
		} else {
			u.percent, u.fillStyle = "", ""
			u.message = fmt.Sprintf(m.tr("已下载 %s"), done)
		}
		return m.settingsOpen && m.settingsAbout
	default:
		return false
	}
}

func (m *workspaceModel) renderUpdates(v *htmlui.View) {
	v.Event("settings-about-nav", htmlui.EventClick)
	v.Attr("settings-about-pane", "hidden", "")
	v.Attr("settings-about-nav", "class", "pencode-settings-nav-item")
	v.RemoveAttr("settings-about-nav", "aria-current")
	if m.settingsAbout && !m.settingsShortcuts && !m.settingsExtensions {
		v.Text("settings-page-title", m.tr("关于"))
		v.RemoveAttr("settings-about-pane", "hidden")
		v.Attr("settings-about-nav", "class", "pencode-settings-nav-item active")
		v.Attr("settings-about-nav", "aria-current", "page")
		v.Attr("settings-appearance-nav", "class", "pencode-settings-nav-item")
		v.RemoveAttr("settings-appearance-nav", "aria-current")
		v.Attr("settings-appearance-pane", "hidden", "")
	}
	if m.session == nil {
		return
	}
	m.session.initUpdates()
	u := m.session.updates
	v.Event("update-action", htmlui.EventClick)
	v.Text("update-version", u.version)
	v.Text("update-status", u.message)
	v.Attr("update-status", "title", u.message)
	setPanelVisible(v, "update-progress", u.percent != "")
	if u.percent != "" {
		v.Attr("update-progress", "aria-valuenow", u.percent)
		v.Attr("update-progress-fill", "style", u.fillStyle)
	}
	label := "检查更新"
	switch {
	case u.stage != "":
		label = "立即安装"
	case u.release.URL != "":
		if u.busy {
			label = "取消下载"
		} else {
			label = "下载更新"
		}
	case u.busy:
		label = "正在检查…"
	}
	v.Text("update-action", m.tr(label))
	if u.busy && (u.release.URL == "" || u.cancelling) {
		v.Attr("update-action", "disabled", "")
	} else {
		v.RemoveAttr("update-action", "disabled")
	}
}

func (m *workspaceModel) requestUpdateInstall() {
	if m.app == nil {
		return
	}
	u := m.session.updates
	u.requested = true
	if m.requestWindowClose() {
		m.app.RequestClose()
	} else if m.closing.action != pencodeCloseWindow && m.fileClose.action != pencodeCloseWindow && m.customClose.action != pencodeCloseWindow {
		u.requested = false
	}
}

// ContinueUpdate passes the verified installer through each remaining window's
// normal close flow. Cancelling leaves the package available for another click.
func (s *Session) ContinueUpdate(stage string) bool {
	if s.active == nil {
		return false
	}
	m := s.active.model
	if old := s.FinishUpdate(); old != "" {
		_ = os.RemoveAll(old)
	}
	s.initUpdates()
	u := s.updates
	u.stage = stage
	u.message = m.tr("安装包已校验，安装完成后将自动重启 Pencode。")
	m.requestUpdateInstall()
	markPencodeRootDirtyByModel(m.fontResources, m)
	return true
}

// FinishUpdate returns ownership of an approved installer to the desktop app.
func (s *Session) FinishUpdate() string {
	u := s.updates
	if u == nil {
		return ""
	}
	s.updates = nil
	if u.cancel != nil {
		u.cancel()
	}
	if u.busy {
		(<-u.results).discard()
	}
	if u.approved {
		return u.stage
	}
	if u.stage != "" {
		_ = os.RemoveAll(u.stage)
	}
	return ""
}
