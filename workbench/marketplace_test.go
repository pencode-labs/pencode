package workbench

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/onix-engine/onix"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/connection"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
	"github.com/pencode-labs/pencode/remote"
)

func TestMarketplaceDirectoryButtonFollowsWorkspace(t *testing.T) {
	app, session := newPencodeTestApp(t)
	model := session.active.model
	mockMarketplace(t, session)
	session.ConfigureConnection(nil, connection.Profile{})
	model.market.open = true
	model.market.directory = t.TempDir()
	for _, screen := range [...]pencodeScreen{pencodeWorkspace, pencodeLauncher} {
		model.screen = screen
		if err := app.Modules().UpdateFrame(1.0 / 60); err != nil {
			t.Fatal(err)
		}
		if err := app.Modules().Dispatch(); err != nil {
			t.Fatal(err)
		}
		model = session.active.model
		for _, remoteMode := range [...]bool{false, true, false} {
			profile := connection.Profile{}
			if remoteMode {
				profile.SSH = remote.Target{Host: "remote"}
			}
			session.connection.workspaceProfile = profile
			markPencodeRootDirtyByModel(model.fontResources, model)
			if err := model.fontResources.SyncHTML(); err != nil {
				t.Fatal(err)
			}
			node, ok := model.fontResources.HTMLNode(model.surface, "market-open-directory")
			if !ok {
				t.Fatal("missing directory button")
			}
			markup, err := node.Serialize()
			if err != nil {
				t.Fatal(err)
			}
			if hidden := strings.Contains(markup, " hidden"); hidden != remoteMode {
				t.Fatalf("directory button visibility in remote mode %v: %s", remoteMode, markup)
			}
			if remoteMode {
				model.handleMarketplaceEvent(&module.ContentEventContext[appProps, appState]{Ref: "market-open-directory"})
				if len(model.market.pending) != 0 {
					t.Fatal("remote workspace started opening a server path locally")
				}
			}
		}
	}
}

func waitMarketTask(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("marketplace operation did not finish")
	}
}

func waitPencodeMarket(t *testing.T, model *workspaceModel) {
	t.Helper()
	market := model.market
	for len(market.pending) != 0 || market.catalogTask != nil {
		for _, task := range market.pending {
			waitMarketTask(t, task.done)
		}
		if task := market.catalogTask; task != nil {
			waitMarketTask(t, task.done)
		}
		if !model.pollMarketplace() {
			t.Fatal("marketplace result was not applied")
		}
	}
}

func TestMarketplaceButtonOutsideWindowDragRegion(t *testing.T) {
	app, session := newPencodeTestApp(t)
	model := session.active.model
	// The headless fixture starts with the adaptive viewport's 1x1 placeholder.
	model.app.GetViewport = func() (int, int) { return 1440, 900 }
	app.World.InsertResource(scene.ViewportSize{Width: 1440, Height: 900, ScaleFactor: 1})
	for _, zoom := range [...]int{70, 100, 150} {
		model.setZoom(model.fontResources, zoom)
		if _, err := app.Step(); err != nil {
			t.Fatal(err)
		}
		width := pencodeViewportWidth
		if viewportWidth, _ := model.app.GetViewport(); viewportWidth > 0 {
			width = float64(viewportWidth)
		}
		scale := float64(zoom) / 100
		for _, id := range [...]string{"marketplace-button", "settings-button", "file-search"} {
			node, ok := model.fontResources.HTMLNode(model.surface, id)
			if !ok {
				t.Fatalf("missing %s", id)
			}
			bounds, ok := node.Bounds()
			if !ok {
				t.Fatalf("missing bounds for %s", id)
			}
			if id == "file-search" {
				center := (float64(bounds.X) + float64(bounds.Width)/2) * scale
				if delta := center - width/2; delta < -0.1 || delta > 0.1 {
					t.Fatalf("file search is not centered at zoom %d: center=%g, viewport width=%g", zoom, center, width)
				}
			}
			for _, fraction := range [...]float64{0.01, 0.5, 0.99} {
				x := (float64(bounds.X) + float64(bounds.Width)*fraction) * scale
				y := (float64(bounds.Y) + float64(bounds.Height)/2) * scale
				if pencodeWindowDragRegion(width, scale, x, y) {
					t.Fatalf("window drag captures %s at zoom %d, (%g, %g)", id, zoom, x, y)
				}
			}
		}
		if !pencodeWindowDragRegion(width, scale, max(110, 100*scale), 20*scale) {
			t.Fatalf("titlebar background no longer drags at zoom %d, viewport width %g", zoom, width)
		}
	}
}

func TestMarketplaceAndSettingsDismissOutsideClick(t *testing.T) {
	app, session := newPencodeTestApp(t)
	mockMarketplace(t, session)
	model := session.active.model
	model.app.GetViewport = func() (int, int) { return 1440, 900 }
	app.World.InsertResource(scene.ViewportSize{Width: 1440, Height: 900, ScaleFactor: 1})
	for _, camera := range app.World.Query[scene.Camera]().All {
		camera.Mut().UpdateViewport(1440, 900)
	}
	state, _ := app.World.GetResource[*input.State]()
	step := func() {
		t.Helper()
		markPencodeRootDirtyByModel(model.fontResources, model)
		if _, err := app.Step(); err != nil {
			t.Fatal(err)
		}
	}
	clickAt := func(x, y float64) {
		t.Helper()
		scale := float64(model.settings.Zoom) / 100
		state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x * scale, Y: y * scale})
		state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x * scale, Y: y * scale})
		step()
	}
	bounds := func(id string) htmlui.Rect {
		t.Helper()
		node, ok := model.fontResources.HTMLNode(model.surface, id)
		if !ok {
			t.Fatalf("missing %s", id)
		}
		rect, ok := node.Bounds()
		if !ok {
			t.Fatalf("missing bounds for %s", id)
		}
		return rect
	}
	for _, zoom := range [...]int{70, 100, 150} {
		model.setZoom(model.fontResources, zoom)
		step()
		button := bounds("marketplace-button")
		marketX, marketY := float64(button.X+button.Width/2), float64(button.Y+button.Height/2)
		clickAt(marketX, marketY)
		waitPencodeMarket(t, model)
		step()
		if !model.market.open {
			t.Fatalf("clicking the titlebar button did not open the marketplace at zoom %d", zoom)
		}
		panel := bounds("marketplace-panel")
		clickAt(float64(panel.X+panel.Width/2), float64(panel.Y+12))
		if !model.market.open {
			t.Fatal("clicking inside the marketplace dismissed it")
		}
		clickAt(marketX, marketY)
		if model.market.open {
			t.Fatal("clicking the marketplace button again did not close it")
		}
		clickAt(marketX, marketY)
		waitPencodeMarket(t, model)
		step()
		if !model.market.open {
			t.Fatalf("the marketplace did not reopen at zoom %d", zoom)
		}
		clickAt(float64(panel.X-30), float64(panel.Y+30))
		if model.market.open {
			t.Fatal("clicking outside the marketplace did not dismiss it")
		}

		settings := bounds("settings-button")
		clickAt(float64(settings.X+settings.Width/2), float64(settings.Y+settings.Height/2))
		if !model.settingsOpen {
			t.Fatalf("clicking the titlebar button did not open settings at zoom %d", zoom)
		}
		panel = bounds("settings-panel")
		entity, ok := model.fontResources.HTMLControl(model.surface, "theme-select")
		if !ok {
			t.Fatal("settings theme select was not mounted")
		}
		if control := model.fontResources.Mut[htmlui.Control](entity); control != nil {
			control.Open = true
		}
		clickAt(float64(panel.X-30), float64(panel.Y+30))
		if !model.settingsOpen {
			t.Fatal("an outside press dismissed settings while an option picker was open")
		}
		if control := model.fontResources.Mut[htmlui.Control](entity); control != nil {
			control.Open = false
		}
		clickAt(float64(panel.X-30), float64(panel.Y+30))
		if model.settingsOpen {
			t.Fatal("clicking outside the settings panel did not dismiss it")
		}
		clickAt(float64(settings.X+settings.Width/2), float64(settings.Y+settings.Height/2))
		if !model.settingsOpen {
			t.Fatalf("the settings panel did not reopen at zoom %d", zoom)
		}
		clickAt(float64(panel.X+panel.Width/2), float64(panel.Y+12))
		if !model.settingsOpen {
			t.Fatal("clicking inside the settings panel dismissed it")
		}
		clickAt(float64(settings.X+settings.Width/2), float64(settings.Y+settings.Height/2))
		if model.settingsOpen {
			t.Fatal("clicking the settings button again did not close it")
		}
	}
}

func TestMarketplaceStateFollowsRetainedViews(t *testing.T) {
	app, session := newPencodeTestApp(t)
	mockMarketplace(t, session)
	workspace := session.active
	model := workspace.model
	model.market.open = true
	model.market.filter = "markdown"
	model.startMarketOperation(pencodeMarketRefresh, "", "")
	model.screen = pencodeLauncher
	if err := app.Modules().UpdateFrame(1.0 / 60); err != nil {
		t.Fatal(err)
	}
	if err := app.Modules().Dispatch(); err != nil {
		t.Fatal(err)
	}
	launcher := session.active
	if launcher == workspace || launcher.model.market != model.market || launcher.model.market.filter != "markdown" {
		t.Fatal("scene switch lost the shared marketplace state")
	}
	waitPencodeMarket(t, launcher.model)
	if len(launcher.model.market.pending) != 0 {
		t.Fatal("launcher did not consume the background operation")
	}
}

func mockMarketplace(t *testing.T, session *Session) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"extensions":[]}`) }))
	t.Cleanup(server.Close)
	session.market.source = extensions.Marketplace{Source: server.URL}
}

func TestMarketplaceRefreshOnlyChecksUpdates(t *testing.T) {
	app, session := newPencodeTestApp(t)
	model := session.active.model
	source := t.TempDir()
	if err := os.Mkdir(filepath.Join(source, "resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "resources", "extension.json"), []byte(`{"id":"test","version":"1.0.0","entry":"test","disabled":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "test"), []byte("disabled fixture"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := extensions.Install(t.Context(), session.backend, source); err != nil {
		t.Fatal(err)
	}
	catalog, err := session.backend.ListExtensions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var downloads, checks atomic.Int32
	var forbidden atomic.Bool
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/extensions.json":
			io.WriteString(w, `{"extensions":[{"name":"test","repository":"https://github.com/pencode-labs/test"}]}`)
		case "/pencode-labs/test/releases/latest":
			checks.Add(1)
			if forbidden.Load() {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.WriteHeader(http.StatusForbidden)
				io.WriteString(w, `{"message":"API rate limit exceeded"}`)
				return
			}
			http.Redirect(w, r, "/pencode-labs/test/releases/tag/v1.1.0", http.StatusFound)
		case "/pencode-labs/test/releases/tag/v1.1.0":
			io.WriteString(w, "release page")
		case "/pencode-labs/test/releases/expanded_assets/v1.1.0":
			fmt.Fprintf(w, `<ul><li><a href="/pencode-labs/test/releases/download/v1.1.0/test-v1.1.0-%s-%s.zip">package</a></li></ul>`, catalog.OS, catalog.Arch)
		case "/pencode-labs/test/releases/download/v1.1.0/test-v1.1.0-" + catalog.OS + "-" + catalog.Arch + ".zip":
			downloads.Add(1)
			http.Error(w, "download fixture", http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	model.market.source = extensions.Marketplace{Source: server.URL + "/extensions.json", GitHub: server.URL, Client: server.Client()}
	for _, ref := range [...]string{"open-marketplace", "close-marketplace", "open-marketplace", "market-refresh"} {
		model.handleMarketplaceEvent(&module.ContentEventContext[appProps, appState]{Ref: ref})
		if task := model.market.pending[""]; task != nil {
			checkMarketProgress(t, app, model, 0, true)
			waitMarketTask(t, task.done)
			model.pollMarketplace()
			checkMarketProgress(t, app, model, 0, true)
		}
		waitPencodeMarket(t, model)
		if model.market.open {
			checkMarketProgress(t, app, model, 0, false)
		}
		if len(model.market.items) != 1 || model.market.items[0].Version != "1.0.0" || model.market.feedback != "" {
			t.Fatal("update check changed the installed extension", model.market.items, model.market.feedback)
		}
		model.cacheMarketRows()
		if !model.market.download || !strings.Contains(model.market.details[3], "1.1.0") || downloads.Load() != 0 {
			t.Fatal("update check did not offer a manual update", model.market.details, downloads.Load())
		}
	}
	if checks.Load() != 2 {
		t.Fatalf("got %d release checks, want 2", checks.Load())
	}
	model.handleMarketplaceEvent(&module.ContentEventContext[appProps, appState]{Ref: "market-download"})
	waitPencodeMarket(t, model)
	if downloads.Load() != 1 || !strings.Contains(model.market.feedback, "HTTP 403") {
		t.Fatal("explicit update did not initiate the download", downloads.Load(), model.market.feedback)
	}
	logs, _ := model.outputStore().Channel(extensions.MarketplaceOutputChannelName).Snapshot()
	if !strings.Contains(logs, "download fixture") || !strings.Contains(logs, "[ERROR] "+model.market.feedback) {
		t.Fatal("download diagnostics did not reach Output", logs)
	}
	forbidden.Store(true)
	model.startMarketOperation(pencodeMarketRefresh, "", "")
	waitPencodeMarket(t, model)
	model.cacheMarketRows()
	if model.market.items[0].Version != "1.0.0" || !strings.Contains(model.market.details[3], "API rate limit exceeded") || model.market.download {
		t.Fatal("failed update check changed installed status", model.market.details)
	}
	logs, _ = model.outputStore().Channel(extensions.MarketplaceOutputChannelName).Snapshot()
	for _, detail := range [...]string{"[INFO] GET ", "HTTP 403", "X-RateLimit-Remaining: 0", "API rate limit exceeded", "[ERROR] test:"} {
		if !strings.Contains(logs, detail) {
			t.Errorf("missing marketplace Output diagnostic %q in %s", detail, logs)
		}
	}
}

func TestMarketplaceCacheSurvivesRestartAndRefreshesWhileClosed(t *testing.T) {
	_, session := newPencodeTestApp(t)
	model := session.active.model
	var requests atomic.Int32
	var offline atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if offline.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, `{"extensions":[{"name":"example"}]}`)
	}))
	defer server.Close()
	source := extensions.Marketplace{Source: server.URL}
	session.market.source = source
	open := &module.ContentEventContext[appProps, appState]{Ref: "open-marketplace"}
	model.handleMarketplaceEvent(open)
	waitPencodeMarket(t, model)
	if len(session.market.listings) != 1 || requests.Load() != 1 {
		t.Fatalf("initial catalog was not fetched exactly once: %v, requests=%d", session.market.listings, requests.Load())
	}
	platform := session.market.platform
	directory := session.market.cacheDirectory
	session.market.stop()
	reopened := &pencodeMarketplace{source: source, cacheDirectory: directory}
	model.market, session.market = reopened, reopened
	model.handleMarketplaceEvent(open)
	waitPencodeMarket(t, model)
	if !reopened.open || len(reopened.listings) != 1 || requests.Load() != 1 {
		t.Fatalf("restarted marketplace did not reuse the catalog: %v, requests=%d", reopened.listings, requests.Load())
	}
	model.handleMarketplaceEvent(&module.ContentEventContext[appProps, appState]{Ref: "close-marketplace"})
	offline.Store(true)
	reopened.catalogDue = time.Now().Add(-time.Second)
	if !model.pollMarketplace() || reopened.catalogTask == nil {
		t.Fatal("closed marketplace did not start its scheduled refresh")
	}
	waitPencodeMarket(t, model)
	if reopened.open || reopened.catalogError == nil || len(reopened.listings) != 1 || requests.Load() != 2 {
		t.Fatalf("failed background refresh discarded the catalog: %v, requests=%d", reopened.listings, requests.Load())
	}
	saved := readMarketCatalog(marketCatalogPath(directory, source, platform))
	if len(saved.Listings) != 1 || saved.CheckedAt.IsZero() {
		t.Fatal("failed refresh replaced the persisted catalog")
	}
	offline.Store(false)
	reopened.catalogDue = time.Now().Add(-time.Second)
	model.pollMarketplace()
	waitPencodeMarket(t, model)
	if reopened.open || reopened.catalogError != nil || requests.Load() != 3 || !reopened.catalogDue.After(time.Now()) {
		t.Fatal("scheduled retry did not recover and rearm the refresh")
	}
}

func marketMarkup(t *testing.T, model *workspaceModel, ref string) string {
	t.Helper()
	node, ok := model.fontResources.HTMLNode(model.surface, ref)
	if !ok {
		t.Fatalf("missing %s", ref)
	}
	text, err := node.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func syncMarket(t *testing.T, model *workspaceModel) {
	t.Helper()
	markPencodeRootDirtyByModel(model.fontResources, model)
	if err := model.fontResources.SyncHTML(); err != nil {
		t.Fatal(err)
	}
}

func checkMarketProgress(t *testing.T, app *onix.App, model *workspaceModel, rows int, refreshing bool) {
	t.Helper()
	syncMarket(t, model)
	const busy = `aria-busy="true"`
	if got := strings.Count(marketMarkup(t, model, "market-list"), busy); got != rows {
		t.Fatalf("got %d busy extensions, want %d", got, rows)
	}
	if got := strings.Contains(marketMarkup(t, model, "market-refresh"), busy); got != refreshing {
		t.Fatalf("refresh busy = %t, want %t", got, refreshing)
	}
	if htmlui.Animating(app.World) != (rows > 0 || refreshing) {
		t.Fatal("marketplace animation does not match pending operations")
	}
	if model.market.feedback != "" || strings.Contains(marketMarkup(t, model, "marketplace-panel"), model.tr("正在读取扩展…")) {
		t.Fatal("unexpected marketplace progress line", model.market.feedback)
	}
}

func TestMarketplaceConcurrentInstalls(t *testing.T) {
	app, session := newPencodeTestApp(t)
	model, market := session.active.model, session.market
	started, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/")
		if id == "slow" {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		if id == "broken" {
			http.Error(w, "missing package", http.StatusNotFound)
			return
		}
		z := zip.NewWriter(w)
		f, err := z.Create(id + "/resources/extension.json")
		if err == nil {
			_, err = fmt.Fprintf(f, `{"id":%q,"version":"1.0.0","entry":"fixture","disabled":true}`, id)
		}
		if err := z.Close(); err != nil {
			t.Error(err)
		}
		if err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	defer market.stop()
	for _, id := range []string{"slow", "fast", "broken"} {
		market.listings = append(market.listings, extensions.Listing{Name: id, Version: "1.0.0", URL: server.URL + "/" + id})
	}
	market.open = true
	selectItem := func(id string) {
		t.Helper()
		market.selected = id
		market.revision++
		syncMarket(t, model)
	}
	markup := func(ref string) string { return marketMarkup(t, model, ref) }
	download := func() {
		model.handleMarketplaceEvent(&module.ContentEventContext[appProps, appState]{Ref: "market-download"})
	}
	selectItem("slow")
	download()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first download did not start")
	}
	first := market.pending["slow"]
	checkMarketProgress(t, app, model, 1, false)
	download()
	if first == nil || market.pending["slow"] != first || !strings.Contains(markup("market-download"), " disabled") {
		t.Fatal("pending extension can be submitted twice")
	}
	if !strings.Contains(markup("market-list"), `data-state="install"`) || strings.Count(markup("marketplace-panel"), model.tr("正在安装扩展…")) != 1 {
		t.Fatal("missing install badge or detail status")
	}
	for _, id := range []string{"fast", "broken"} {
		selectItem(id)
		if strings.Contains(markup("market-download"), " disabled") || strings.Contains(markup("market-install"), " disabled") {
			t.Fatal("another installation blocked the available install actions")
		}
		download()
		checkMarketProgress(t, app, model, 2, false)
		task := market.pending[id]
		if task == nil {
			t.Fatalf("%s did not start", id)
		}
		waitMarketTask(t, task.done)
		model.pollMarketplace()
	}
	if len(market.items) != 1 || market.items[0].ID != "fast" || !strings.Contains(market.feedback, "HTTP 404") || market.pending["slow"] != first {
		t.Fatal("one result changed another installation", market.items, market.feedback)
	}
	close(release)
	waitPencodeMarket(t, model)
	syncMarket(t, model)
	if htmlui.Animating(app.World) || strings.Contains(markup("market-list"), `aria-busy="true"`) {
		t.Fatal("completed installations left a spinner running")
	}
	if len(market.items) != 2 || market.items[0].ID != "fast" || market.items[1].ID != "slow" || market.selected != "broken" {
		t.Fatal("out-of-order completion lost an installation or changed selection", market.items, market.selected)
	}
}

func TestMarketplaceUpdateCheckFailurePreservesInstalledStatus(t *testing.T) {
	_, session := newPencodeTestApp(t)
	model := session.active.model
	model.market.items = []extensions.Installed{{ExtensionManifest: extensions.Manifest{ID: "test", Version: "1.0.0"}}}
	model.market.listings = []extensions.Listing{{Name: "test", Problem: "HTTP 403"}}
	model.cacheMarketRows()
	status := model.market.details[3]
	if !strings.Contains(status, model.tr("已安装")) || !strings.Contains(status, fmt.Sprintf(model.tr("更新检查失败：%s"), "HTTP 403")) || model.market.download {
		t.Fatal("update check failure was confused with an installation failure", status)
	}
}

func TestMarketplaceDownloadActions(t *testing.T) {
	app, session := newPencodeTestApp(t)
	m := session.active.model
	const id, name, description = "web-server", "Web Server", "Serve files from the current project over HTTP."
	m.market.open = true
	m.market.listings = []extensions.Listing{{Name: id, DisplayName: name, Description: description, Version: "1.10.0", URL: "https://example.com/package.zip"}}
	m.market.selected, m.market.filter = id, name
	markup := func(ref string) string { return marketMarkup(t, m, ref) }
	for _, screen := range [...]pencodeScreen{pencodeWorkspace, pencodeLauncher} {
		m.screen = screen
		if err := app.Modules().UpdateFrame(1.0 / 60); err != nil {
			t.Fatal(err)
		}
		if err := app.Modules().Dispatch(); err != nil {
			t.Fatal(err)
		}
		m = session.active.model
		for _, state := range []struct {
			version, label     string
			visible, installed bool
		}{
			{label: "安装扩展", visible: true},
			{version: "1.9.0", label: "更新扩展", visible: true, installed: true},
			{version: "1.10.0", label: "更新扩展", installed: true},
			{version: "1.11.0", label: "更新扩展", installed: true},
		} {
			m.market.items = nil
			if state.installed {
				m.market.items = []extensions.Installed{{ExtensionManifest: extensions.Manifest{ID: id, Name: name, Description: description, Version: state.version}}}
			}
			m.market.revision++
			syncMarket(t, m)
			panel := markup("marketplace-panel")
			for _, label := range [...]string{name, description} {
				if strings.Count(panel, ">"+label+"<") != 2 {
					t.Fatalf("expected %q in the row and details for version %q", label, state.version)
				}
			}
			download := markup("market-download")
			if !strings.Contains(download, m.tr(state.label)) || strings.Contains(download, " hidden") == state.visible {
				t.Fatalf("unexpected download action for %s: %s", state.version, download)
			}
			uninstall := markup("market-uninstall")
			if strings.Contains(uninstall, " disabled") == state.installed {
				t.Fatalf("unexpected uninstall action: %s", uninstall)
			}
		}
	}
}

func TestMarketplaceUpdateReplacesLoadedContributions(t *testing.T) {
	_, session := newPencodeTestApp(t)
	model := session.active.model
	model.setExtensionState("test", pencodeExtensionLoaded)
	model.importExtensionSettings("test", "Test", []peb.Setting{{ID: "old", Label: "Old setting", Type: peb.SettingBoolean, Default: []byte("true")}})
	model.extensionIcons = map[string][]byte{"peb://test/resources/old.svg": []byte("old")}
	model.applyMarketResult(&pencodeMarketResult{
		op: pencodeMarketUpdate, id: "test",
		items: []extensions.Installed{{ExtensionManifest: extensions.Manifest{ID: "test", Version: "1.1.0"}}},
		bundles: map[string]*extensions.Bundle{"test": {
			ID: "test", Label: "Test", Icons: map[string][]byte{"peb://test/resources/new.svg": []byte("new")},
			Settings: []peb.Setting{{ID: "new", Label: "New setting", Type: peb.SettingBoolean, Default: []byte("true")}},
		}},
	})
	if model.extensionStates["test"] != pencodeExtensionLoaded {
		t.Fatal("updated extension was not reloaded")
	}
	if len(model.extensionIcons["peb://test/resources/old.svg"]) != 0 || string(model.extensionIcons["peb://test/resources/new.svg"]) != "new" {
		t.Fatal("update retained old resources or discarded new contributions")
	}
	if len(model.extensionSettings) != 1 || model.extensionSettings[0].schema[0].ID != "new" {
		t.Fatal("update did not replace extension settings")
	}
}

func TestMarketplaceTabsAndSearch(t *testing.T) {
	app, session := newPencodeTestApp(t)
	model, m := session.active.model, session.market
	m.open = true
	for _, id := range []string{"current", "local", "missing", "newer", "problem"} {
		m.items = append(m.items, extensions.Installed{ExtensionManifest: extensions.Manifest{ID: id, Version: "1.9.0"}})
	}
	m.listings = []extensions.Listing{
		{Name: "available", DisplayName: "Available", URL: "package"},
		{Name: "current", Version: "1.9.0", URL: "package"},
		{Name: "missing", Version: "1.10.0"},
		{Name: "newer", Version: "1.10.0", URL: "package"},
		{Name: "problem", Version: "1.10.0", URL: "package", Problem: "offline"},
	}
	for _, screen := range [...]pencodeScreen{pencodeWorkspace, pencodeLauncher} {
		model.screen = screen
		if err := app.Modules().UpdateFrame(1.0 / 60); err != nil {
			t.Fatal(err)
		}
		if err := app.Modules().Dispatch(); err != nil {
			t.Fatal(err)
		}
		model = session.active.model
		event := func(ref, value string) {
			t.Helper()
			if !model.handleMarketplaceEvent(&module.ContentEventContext[appProps, appState]{Ref: ref, Event: htmlui.Event{Value: value}}) {
				t.Fatalf("unhandled %s", ref)
			}
			syncMarket(t, model)
		}
		event("market-search", "")
		for _, test := range []struct {
			tab, selected string
			count         int
		}{
			{"market-all", "current", 6},
			{"market-installed", "current", 5},
			{"market-uninstalled", "available", 1},
			{"market-updates", "newer", 1},
		} {
			event(test.tab, "")
			if !strings.Contains(marketMarkup(t, model, test.tab), `aria-selected="true"`) || len(m.rows) != test.count || m.selected != test.selected {
				t.Fatalf("%s: selection %q, rows %v", test.tab, m.selected, m.rows)
			}
			if badge := marketMarkup(t, model, "market-update-count"); strings.Contains(badge, " hidden") || !strings.Contains(badge, ">1<") {
				t.Fatalf("%s: update badge %s", test.tab, badge)
			}
		}
		event("market-search", "LOCAL")
		if len(m.rows) != 0 || m.selected != "" || m.download || m.selectedItem != nil || !strings.Contains(marketMarkup(t, model, "market-actions"), " hidden") {
			t.Fatal("no matches retained a selection or actions")
		}
		event("market-installed", "")
		if len(m.rows) != 1 || m.selected != "local" || m.selectedListing != nil || len(m.updates) != 1 {
			t.Fatal("search should include local installs without changing the update total")
		}
		event("market-search", "no matches")
	}
}

func TestMarketplaceUpdateAll(t *testing.T) {
	app, session := newPencodeTestApp(t)
	model, m := session.active.model, session.market
	model.app.GetViewport = func() (int, int) { return 1440, 900 }
	app.World.InsertResource(scene.ViewportSize{Width: 1440, Height: 900, ScaleFactor: 1})
	for _, camera := range app.World.Query[scene.Camera]().All {
		camera.Mut().UpdateViewport(1440, 900)
	}
	state, _ := app.World.GetResource[*input.State]()
	var downloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		version, id, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if version == "2.0.0" && downloads.Add(1) == 1 && id == "broken" {
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		z := zip.NewWriter(w)
		f, err := z.Create(id + "/resources/extension.json")
		if err == nil {
			_, err = fmt.Fprintf(f, `{"id":%q,"version":%q,"entry":"fixture","disabled":%t}`, id, version, version == "1.0.0")
		}
		if err != nil {
			t.Error(err)
		}
		if err := z.Close(); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	defer m.stop()
	for _, id := range []string{"broken", "good"} {
		l := extensions.Listing{Name: id, Version: "1.0.0", URL: server.URL + "/1.0.0/" + id}
		item, _, err := m.source.Install(t.Context(), session.backend, l, false)
		if err != nil {
			t.Fatal(err)
		}
		m.items = append(m.items, item)
		m.listings = append(m.listings, extensions.Listing{Name: id, Version: "2.0.0", URL: server.URL + "/2.0.0/" + id})
	}
	m.open, m.filter = true, "broken"
	m.revision++
	syncMarket(t, model)
	if _, err := app.Step(); err != nil {
		t.Fatal(err)
	}
	editorContextClick(t, app, model, state, "market-update-count")
	if m.tab != marketUpdates {
		t.Fatal("clicking the count did not select the updates tab")
	}
	update := func() {
		model.handleMarketplaceEvent(&module.ContentEventContext[appProps, appState]{Ref: "market-update-all"})
	}
	if len(m.rows) != 1 || len(m.updates) != 2 || strings.Contains(marketMarkup(t, model, "market-update-all"), " hidden") {
		t.Fatal("update all should include updates outside the search results")
	}
	editorContextClick(t, app, model, state, "market-update-all")
	if m.pending[""] == nil {
		t.Fatal("clicking update all did not start a batch")
	}
	update()
	checkMarketProgress(t, app, model, 1, false)
	if !strings.Contains(marketMarkup(t, model, "market-update-all"), " disabled") {
		t.Fatal("batch did not guard against repeated clicks")
	}
	waitMarketTask(t, m.pending[""].done)
	model.pollMarketplace()
	// The next target is hidden by the search until the filter is cleared.
	checkMarketProgress(t, app, model, 0, true)
	model.handleMarketplaceEvent(&module.ContentEventContext[appProps, appState]{Ref: "market-search"})
	checkMarketProgress(t, app, model, 1, false)
	waitPencodeMarket(t, model)
	syncMarket(t, model)
	if downloads.Load() != 2 || len(m.updates) != 1 || m.updates[0].Name != "broken" || m.feedback != fmt.Sprintf(model.tr("更新完成，成功 %d 个，失败 %d 个"), 1, 1) {
		t.Fatal("a failed update interrupted the batch or was lost", m.updates, m.feedback, downloads.Load())
	}
	update()
	waitPencodeMarket(t, model)
	syncMarket(t, model)
	if downloads.Load() != 3 || len(m.rows) != 0 || len(m.updates) != 0 || m.selected != "" || m.details[0] != model.tr("暂无可用更新") {
		t.Fatal("retry did not clear the updates tab", m.rows, m.feedback, downloads.Load())
	}
	for _, ref := range []string{"market-update-count", "market-update-all"} {
		if !strings.Contains(marketMarkup(t, model, ref), " hidden") {
			t.Fatalf("%s still visible without updates", ref)
		}
	}
	catalog, err := session.backend.ListExtensions(t.Context())
	if err != nil || len(catalog.Items) != 2 {
		t.Fatal(catalog.Items, err)
	}
	for _, item := range catalog.Items {
		if !item.Disabled || item.Version != "2.0.0" {
			t.Fatal("batch failed to update or changed disabled state", item)
		}
	}
}
