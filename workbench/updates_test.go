package workbench

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/module"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/internal/updater/download"
)

func TestUpdateDownloadReportsBeforeCompletion(t *testing.T) {
	const payload = "download"
	name := "update" + map[string]string{"linux": ".deb", "darwin": ".pkg", "windows": ".exe"}[runtime.GOOS]
	for _, known := range []bool{false, true} {
		t.Run(fmt.Sprintf("knownSize=%t", known), func(t *testing.T) {
			resume := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/checksums" {
					fmt.Fprintf(w, "%x  %s\n", sha256.Sum256([]byte(payload)), name)
					return
				}
				if known {
					w.Header().Set("Content-Length", "8")
				}
				io.WriteString(w, payload[:4])
				w.(http.Flusher).Flush()
				select {
				case <-resume:
					io.WriteString(w, payload[4:])
				case <-r.Context().Done():
				}
			}))
			defer server.Close()
			root := t.TempDir()
			u := &pencodeUpdates{root: root, executable: filepath.Join(root, "pencode"), release: download.Release{
				Name: name, URL: server.URL + "/package", Checksums: server.URL + "/checksums",
			}}
			wakes := make(chan struct{}, 1)
			m := &workspaceModel{settingsOpen: true, settingsAbout: true, session: &Session{updates: u}, app: &module.Host{RequestRender: func() {
				select {
				case wakes <- struct{}{}:
				default:
				}
			}}}
			defer m.session.FinishUpdate()
			m.handleUpdateEvent("update-action")
			poll := func() {
				t.Helper()
				select {
				case <-wakes:
					m.pollUpdates()
				case <-time.After(5 * time.Second):
					t.Fatalf("timed out waiting for update: %+v", u)
				}
			}
			for u.busy && !strings.Contains(u.message, "4 B") {
				poll()
			}
			if !u.busy || u.stage != "" || known != (u.percent == "50") {
				t.Fatalf("partial transfer: %+v", u)
			}
			release := u.release
			m.handleUpdateEvent("update-action")
			for u.busy {
				poll()
			}
			if u.message != "下载已取消" || u.release != release || u.stage != "" || u.percent != "" || u.fillStyle != "" {
				t.Fatalf("cancelled transfer: %+v", u)
			}
			close(resume)
			m.handleUpdateEvent("update-action")
			for u.busy {
				poll()
			}
			if u.stage == "" || u.approved || u.percent != "" {
				t.Fatalf("verified installer: %+v", u)
			}
		})
	}
}

func TestUpdatePassesInstallerThroughWindowClose(t *testing.T) {
	stage := t.TempDir()
	first := &Session{updates: &pencodeUpdates{stage: stage}}
	closed := false
	clean := &workspaceModel{session: first, app: &module.Host{RequestClose: func() { closed = true }}}
	clean.handleUpdateEvent("update-action")
	if !closed || first.FinishUpdate() != stage || first.FinishUpdate() != "" {
		t.Fatal("the install click did not hand off the package exactly once")
	}
	other := new(Session)
	if other.ContinueUpdate(stage) {
		t.Fatal("window still loading consumed the package")
	}
	file := &openFile{Path: "unsaved.go", Dirty: true}
	m := &workspaceModel{session: other, app: clean.app, tabs: []string{file.Path}, files: map[string]*openFile{file.Path: file}}
	other.active = &Mod{model: m}
	closed = false
	if !other.ContinueUpdate(stage) || closed || len(m.closing.targets) != 1 || other.updates.approved {
		t.Fatal("another window's unsaved changes were skipped")
	}
	m.clearCloseRequest()
	if !file.Dirty || other.updates.requested || other.updates.stage != stage {
		t.Fatal("cancellation lost the download or unsaved edits")
	}
	file.Dirty = false
	m.handleUpdateEvent("update-action")
	if !closed || other.FinishUpdate() != stage {
		t.Fatal("retry did not hand off the same installer")
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateResultsAndRetry(t *testing.T) {
	u := &pencodeUpdates{busy: true, results: make(chan pencodeUpdateResult, 1)}
	m := &workspaceModel{session: &Session{updates: u}}
	if m.pollUpdates() {
		t.Fatal("empty queue changed UI")
	}
	u.results <- pencodeUpdateResult{err: errors.New("offline")}
	if !m.pollUpdates() || u.busy || u.message != "更新失败：offline" {
		t.Fatalf("%+v", u)
	}
	u.results = make(chan pencodeUpdateResult, 1)
	u.results <- pencodeUpdateResult{release: download.Release{Tag: "v1.1.0", URL: "download"}}
	if !m.pollUpdates() || u.release.Tag != "v1.1.0" || u.stage != "" {
		t.Fatalf("%+v", u)
	}
	u.busy = true
	u.results = make(chan pencodeUpdateResult, 1)
	u.results <- pencodeUpdateResult{err: errors.New("download failed")}
	if !m.pollUpdates() || u.busy || u.release.URL != "download" || u.stage != "" {
		t.Fatalf("failed download did not remain retryable: %+v", u)
	}
	u.results = make(chan pencodeUpdateResult, 1)
	u.results <- pencodeUpdateResult{release: u.release, stage: "staged"}
	if !m.pollUpdates() || u.stage != "staged" || u.approved {
		t.Fatalf("%+v", u)
	}
}

func TestUpdateRestartCancellation(t *testing.T) {
	u := &pencodeUpdates{stage: "staged", requested: true}
	m := &workspaceModel{session: &Session{updates: u}}
	m.clearCloseRequest()
	if u.requested || u.approved || u.stage != "staged" {
		t.Fatal("cancelled restart lost staging or approved update")
	}
	u.requested = true
	if !m.requestWindowClose() || !u.approved {
		t.Fatal("clean close did not approve restart")
	}
}

func TestUpdatePollingWarmAllocations(t *testing.T) {
	m := &workspaceModel{session: &Session{updates: &pencodeUpdates{}}}
	if n := testing.AllocsPerRun(100, func() { m.pollUpdates() }); n != 0 {
		t.Fatalf("idle polling allocated %g", n)
	}
}

func TestUpdateSettingsControls(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	m.settingsOpen = true
	u := &pencodeUpdates{root: t.TempDir(), version: "v1.0.0"}
	m.session.updates = u
	markPencodeRootDirtyByModel(m.fontResources, m)
	if _, err := app.Step(); err != nil {
		t.Fatal(err)
	}
	editorContextClick(t, app, m, state, "settings-about-nav")
	if !m.settingsAbout || m.settingsShortcuts || m.settingsExtensions {
		t.Fatal("about category was not selected")
	}
	assertAction := func(label string, disabled bool) {
		t.Helper()
		markPencodeRootDirtyByModel(m.fontResources, m)
		languageInteractionStep(t, app)
		editorContextBounds(t, m, "update-action")
		node, _ := m.fontResources.HTMLNode(m.surface, "update-action")
		if _, got := node.Attribute("disabled"); got != disabled {
			t.Fatalf("%s: disabled = %v, want %v", label, got, disabled)
		}
		markup, err := htmlui.Serialize(app.World, m.surface)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(markup, ">"+label+"</button>") {
			t.Fatalf("update action label %q not rendered", label)
		}
	}
	complete := func(result pencodeUpdateResult) {
		t.Helper()
		u.results = make(chan pencodeUpdateResult, 1)
		u.results <- result
		if !m.pollUpdates() {
			t.Fatal("update result did not change UI")
		}
	}
	assertAction("检查更新", false)
	u.busy = true
	assertAction("正在检查…", true)
	if !m.handleUpdateEvent("update-action") || u.results != nil {
		t.Fatal("busy action started another update")
	}
	complete(pencodeUpdateResult{err: errors.New("offline")})
	assertAction("检查更新", false)
	complete(pencodeUpdateResult{})
	assertAction("检查更新", false)
	complete(pencodeUpdateResult{release: download.Release{Tag: "v1.1.0", URL: "download"}})
	assertAction("下载更新", false)
	u.busy = true
	assertAction("取消下载", false)
	u.progress = make(chan updateProgress, 1)
	u.progress <- updateProgress{done: 1024, total: -1}
	if !m.pollUpdates() || u.message != "已下载 1.0 KiB" || u.percent != "" {
		t.Fatalf("unknown download size: %+v", u)
	}
	u.progress <- updateProgress{done: 1024, total: 4096}
	if !m.pollUpdates() || u.message != "25% · 1.0 KiB / 4.0 KiB" {
		t.Fatalf("known download size: %+v", u)
	}
	assertAction("取消下载", false)
	bar, _ := m.fontResources.HTMLNode(m.surface, "update-progress")
	fill, _ := m.fontResources.HTMLNode(m.surface, "update-progress-fill")
	if percent, _ := bar.Attribute("aria-valuenow"); percent != "25" {
		t.Fatalf("progress bar value = %q", percent)
	}
	if _, hidden := bar.Attribute("hidden"); hidden {
		t.Fatal("download progress is hidden")
	}
	if style, _ := fill.Attribute("style"); style != "width:25%" {
		t.Fatalf("progress bar style = %q", style)
	}
	trackBounds := editorContextBounds(t, m, "update-progress")
	fillBounds := editorContextBounds(t, m, "update-progress-fill")
	if delta := fillBounds.Width - trackBounds.Width/4; delta < -1 || delta > 1 {
		t.Fatalf("rendered progress width = %.1f of %.1f", fillBounds.Width, trackBounds.Width)
	}
	u.progress <- updateProgress{done: 4096, total: 4096}
	complete(pencodeUpdateResult{err: errors.New("offline")})
	assertAction("下载更新", false)
	if m.pollUpdates() || u.percent != "" {
		t.Fatal("progress overwrote the download error")
	}
	u.busy = true
	cancelled := false
	u.cancel = func() { cancelled = true }
	assertAction("取消下载", false)
	editorContextClick(t, app, m, state, "update-action")
	if !cancelled || !u.cancelling {
		t.Fatal("cancel click did not stop the download")
	}
	assertAction("取消下载", true)
	stage := t.TempDir()
	complete(pencodeUpdateResult{release: u.release, stage: stage})
	if _, err := os.Stat(stage); !os.IsNotExist(err) || u.stage != "" || u.message != "下载已取消" {
		t.Fatalf("cancelled download kept a late installer: %+v, stat: %v", u, err)
	}
	assertAction("下载更新", false)
	complete(pencodeUpdateResult{release: u.release, stage: "staged"})
	assertAction("立即安装", false)
	m.clearCloseRequest()
	assertAction("立即安装", false)
	u.stage, u.root = "", ""
	u.release = download.Release{}
	assertAction("检查更新", false)
	editorContextClick(t, app, m, state, "update-action")
	if u.busy || u.results != nil {
		t.Fatal("unsupported installation started an update")
	}
	markup, err := htmlui.Serialize(app.World, m.surface)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(markup, `data-ref="settings-feedback" role="status">无法检查更新：请先安装支持自动更新的发行包</div>`) {
		t.Fatal("unsupported update feedback is missing or hidden")
	}
	for _, ref := range []string{"check-update", "download-update", "restart-update"} {
		if _, ok := m.fontResources.HTMLNode(m.surface, ref); ok {
			t.Fatalf("obsolete update button %s remains", ref)
		}
	}
	editorContextClick(t, app, m, state, "settings-appearance-nav")
	if m.settingsAbout {
		t.Fatal("about category remained selected after switching to appearance")
	}
}
