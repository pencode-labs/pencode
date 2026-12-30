package workbench

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/connection"
	"github.com/pencode-labs/pencode/remote"
)

func TestLauncherLayoutAndActions(t *testing.T) {
	app, s := newPencodeTestLauncher(t)
	m := s.active.model
	for _, camera := range app.World.Query[scene.Camera]().All {
		camera.Mut().UpdateViewport(1440, 900)
	}
	s.ConfigureConnection(nil, connection.Profile{})
	t.Cleanup(s.Close)
	windows := 0
	s.SetWindowOpener(func(paths []string, profile connection.Profile) error {
		if paths != nil || profile.Remote() {
			t.Fatal("expected a blank local window")
		}
		windows++
		return nil
	})
	for i := range pencodeRecentProjectLimit {
		entry := pencodeRecentProject{Path: filepath.Join("/workspace", strings.Repeat("long-project-path/", i), "project")}
		entry.prepare()
		s.recentProjects.remember(entry)
	}
	m.changeLanguage("en")
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	bounds := func(ref string) htmlui.Rect { return editorContextBounds(t, m, ref) }
	start, recent := bounds("launcher-start"), bounds("recent-projects-title")
	first, last := bounds(recentProjectRefs[0].open), bounds(recentProjectRefs[pencodeRecentProjectLimit-1].open)
	if start.X < 180 || start.X+start.Width >= recent.X || start.Y != recent.Y || first.X < recent.X-10 || last.Y+last.Height > 900 {
		t.Fatalf("unexpected wide layout: start=%+v recent=%+v first=%+v last=%+v", start, recent, first, last)
	}
	state, _ := app.World.GetResource[*input.State]()
	click := func(id string) { editorContextClick(t, app, m, state, id) }
	state.Enqueue(input.Event{Kind: input.EventMouseMove, X: float64(first.X + 15), Y: float64(first.Y + 12)})
	languageInteractionStep(t, app)
	if m.tooltip.text != s.recentProjects.entries[0].Path {
		t.Fatalf("missing full path tooltip: %q", m.tooltip.text)
	}
	click(recentProjectRefs[0].remove)
	if s.recentProjects.count != pencodeRecentProjectLimit-1 || m.fileIO != nil && len(m.fileIO.pending) != 0 {
		t.Fatal("remove action opened a project or left it in history")
	}
	click("launcher-window")
	if windows != 1 {
		t.Fatal("new window action did not reach window opener")
	}
	keys := keymapState(m.settings.Bindings["new-window"], runtime.GOOS)
	if !m.handleShortcutKeys(m.fontResources, keys, runtime.GOOS) || windows != 2 {
		t.Fatal("new window shortcut did not reach window opener")
	}
	click("launcher-connect")
	if !s.connection.open || !s.connection.formOpen {
		t.Fatal("missing first-connection form")
	}
	m.connectionEvent("connection-close", "")
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	click("launcher-settings")
	if !m.settingsOpen {
		t.Fatal("launcher did not open settings")
	}
	click("settings-button")
	mockMarketplace(t, s)
	click("launcher-extensions")
	waitPencodeMarket(t, m)
	if !m.market.open {
		t.Fatal("launcher did not open extensions")
	}
	click("marketplace-button")
	m.app.GetViewport = func() (int, int) { return 540, 800 }
	app.World.InsertResource(scene.ViewportSize{Width: 540, Height: 800, ScaleFactor: 1})
	for _, camera := range app.World.Query[scene.Camera]().All {
		camera.Mut().UpdateViewport(540, 800)
	}
	languageInteractionStep(t, app)
	start, recent = bounds("launcher-settings"), bounds("recent-projects-title")
	first = bounds(recentProjectRefs[0].open)
	if recent.Y < start.Y+start.Height || first.X+first.Width > 540 {
		t.Fatalf("unexpected stacked layout: settings=%+v recent=%+v first=%+v", start, recent, first)
	}
}

func TestLauncherRecentFilter(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	h := LoadRecentProjects("")
	local := pencodeRecentProject{Path: filepath.Join(home, "workspace"), Name: "Project A"}
	remoteEntry := pencodeRecentProject{Path: local.Path, Name: "Project B", Profile: connection.Profile{Name: "Dev Host", SSH: remote.Target{Host: "test"}}}
	for _, entry := range []*pencodeRecentProject{&local, &remoteEntry} {
		entry.prepare()
		h.remember(*entry)
	}
	if local.displayPath != filepath.Join("~", "workspace") || remoteEntry.displayPath != local.Path || remoteEntry.host != "Dev Host" {
		t.Fatal("local and remote display paths were not distinguished")
	}
	app, s := newPencodeTestLauncherWithHistory(t, h)
	m := s.active.model
	for _, camera := range app.World.Query[scene.Camera]().All {
		camera.Mut().UpdateViewport(1440, 900)
	}
	languageInteractionStep(t, app)
	state, _ := app.World.GetResource[*input.State]()
	click := func(id string) { editorContextClick(t, app, m, state, id) }
	press := func(key input.KeyCode) {
		state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: key})
		state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: key})
		languageInteractionStep(t, app)
	}
	search := func(query string, count int) {
		t.Helper()
		click("recent-search")
		if !pencodeControlFocused(m.fontResources, m.surface, "recent-query") {
			t.Fatalf("filter not focused: %+v", m.recentFilter)
		}
		state.Enqueue(input.Event{Kind: input.EventTextInput, Text: query})
		languageInteractionStep(t, app)
		if m.recentFilter.count != count || m.recentFilter.query != query {
			t.Fatalf("filter %q: %+v", query, m.recentFilter)
		}
	}
	search("dev HOST", 1)
	if m.recentFilter.current != 0 {
		t.Fatal("host match selected a local project")
	}
	press(input.KeyEscape)
	if m.recentFilter.open || m.recentFilter.count != 2 {
		t.Fatalf("did not reset filter: %+v", m.recentFilter)
	}
	search("none!", 0)
	click("recent-cancel")
	search(filepath.Join("~", "workspace"), 1)
	if m.recentFilter.current != 1 {
		t.Fatal("abbreviated path did not select the local project")
	}
	press(input.KeyEscape)
	search("pRoJeCt", 2)
	press(input.KeyDown)
	if m.recentFilter.current != 1 {
		t.Fatalf("wrong selection: %+v", m.recentFilter)
	}
	press(input.KeyUp)
	if m.recentFilter.current != 0 {
		t.Fatal("up did not return to the first match")
	}
	if err := h.remove(remoteEntry); err != nil {
		t.Fatal(err)
	}
	languageInteractionStep(t, app)
	if m.recentFilter.count != 1 || m.recentFilter.current != 0 {
		t.Fatalf("stale history selection: %+v", m.recentFilter)
	}
	if err := os.Mkdir(local.Path, 0700); err != nil {
		t.Fatal(err)
	}
	press(input.KeyEnter)
	if err := awaitFileIO(t, m); err != nil || m.projectPath != local.Path {
		t.Fatalf("selected project not opened: %q, %v", m.projectPath, err)
	}
}
