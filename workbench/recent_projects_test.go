package workbench

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/connection"
	"github.com/pencode-labs/pencode/remote"
)

func TestRecentProjectsPersistsBoundedOrderAndDeletion(t *testing.T) {
	directory := t.TempDir()
	h := LoadRecentProjects(directory)
	for i := range 12 {
		entry := pencodeRecentProject{Path: fmt.Sprintf("/projects/项目 %d", i)}
		entry.prepare()
		if err := h.remember(entry); err != nil {
			t.Fatal(err)
		}
	}
	h = LoadRecentProjects(directory)
	if h.count != 10 || h.entries[0].Path != "/projects/项目 11" || h.entries[9].Path != "/projects/项目 2" {
		t.Fatalf("unexpected recent projects: %+v", h)
	}
	reopened := h.entries[5]
	if err := h.remember(reopened); err != nil {
		t.Fatal(err)
	}
	h = LoadRecentProjects(directory)
	if h.count != 10 || h.entries[0] != reopened {
		t.Fatal("reopening did not persist recency or duplicated a project")
	}
	for h.count > 0 {
		if err := h.remove(h.entries[h.count/2]); err != nil {
			t.Fatal(err)
		}
		h = LoadRecentProjects(directory)
	}
	if h.entries != [pencodeRecentProjectLimit]pencodeRecentProject{} {
		t.Fatal("removed entries retained references")
	}
}

func TestRecentProjectsDeviceIdentityAndAllocations(t *testing.T) {
	h := LoadRecentProjects("")
	entries := [...]pencodeRecentProject{
		{Path: "/projects/app"},
		{Path: "/projects/app", Profile: connection.Profile{SSH: remote.Target{Host: "one"}}},
		{Path: "/projects/app", Profile: connection.Profile{SSH: remote.Target{Host: "two"}}},
		{Path: "/projects/app", Profile: connection.Profile{WebSocket: remote.WebSocketTarget{Address: "ws://one/ws", Token: "secret"}}},
		{Path: "/projects/app", Profile: connection.Profile{WebSocket: remote.WebSocketTarget{Address: "ws://two/ws", Token: "secret"}}},
	}
	for i := range entries {
		entries[i].prepare()
		h.remember(entries[i])
	}
	if h.count != len(entries) {
		t.Fatal("identical paths on separate devices were merged")
	}
	rotated := entries[3]
	rotated.Profile.WebSocket.Token = "rotated"
	h.remember(rotated)
	if h.count != len(entries) {
		t.Fatal("token rotation duplicated a recent project")
	}
	if allocations := testing.AllocsPerRun(100, func() {
		h.remember(entries[0])
		h.remember(entries[1])
	}); allocations != 0 {
		t.Fatalf("in-memory recency allocated %g times", allocations)
	}
}

func TestRecentProjectsIgnoresCorruptStorage(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "recent-projects.json"), []byte(`[{"path":"/partial"},`), 0o600); err != nil {
		t.Fatal(err)
	}
	if h := LoadRecentProjects(directory); h.count != 0 {
		t.Fatal("corrupt storage supplied recent projects")
	}
}

func TestRecentProjectsLauncherOpenAndRemove(t *testing.T) {
	app, session := newPencodeTestApp(t)
	m := session.active.model
	directory := m.projectPath
	step := func() {
		t.Helper()
		for range 3 {
			if err := app.Modules().UpdateFrame(1.0 / 60); err != nil {
				t.Fatal(err)
			}
			if err := app.Modules().Dispatch(); err != nil {
				t.Fatal(err)
			}
			languageInteractionStep(t, app)
		}
		m = session.active.model
	}
	closeProject := func() {
		m.discardProject(m.activeProjectState())
		step()
		if session.active.screen != pencodeLauncher {
			t.Fatal("did not return to launcher")
		}
	}
	click := func(ref string) {
		t.Helper()
		for entity, access := range m.fontResources.Query[htmlui.Component[pencodeRecentProjectProps, struct{}]]() {
			component := access.Get()
			if component.Props.Model == m && component.Props.Entry.Path == directory {
				component.Definition.Behavior.HandleEvent(&htmlui.ComponentEventContext[pencodeRecentProjectProps, struct{}]{
					World: app.World, Component: entity, Props: &component.Props, Ref: ref, Event: htmlui.Event{Kind: htmlui.EventClick},
				})
				return
			}
		}
		t.Fatal("recent project row missing from launcher")
	}
	closeProject()
	click("open")
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	step()
	if session.active.screen != pencodeWorkspace || m.projectPath != directory || session.recentProjects.count != 1 {
		t.Fatal("recent project did not open or was duplicated")
	}
	closeProject()
	click("remove")
	step()
	for _, access := range m.fontResources.Query[htmlui.Component[pencodeRecentProjectProps, struct{}]]() {
		if access.Get().Props.Model == m {
			t.Fatal("removed recent row remained mounted")
		}
	}
	if h := LoadRecentProjects(filepath.Dir(session.recentProjects.file)); h.count != 0 {
		t.Fatal("removed project reappeared after reload")
	}
	if _, err := os.Stat(directory); err != nil {
		t.Fatal("removing history changed the project directory", err)
	}
	m.openRecentProject(pencodeRecentProject{Path: filepath.Join(directory, "missing")})
	if err := awaitFileIO(t, m); err == nil || session.recentProjects.count != 0 || m.screen != pencodeLauncher {
		t.Fatal("failed project open entered history or left the launcher")
	}
}

func TestRecentProjectsRefreshesOpenLocalWindow(t *testing.T) {
	app, local := newPencodeTestApp(t)
	m := local.active.model
	localPath := m.projectPath
	m.toggleProjectMenu(m.fontResources)
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	if !m.openProjectMenuRecent(m.fontResources, true) {
		t.Fatal("could not open the local window's recent projects submenu")
	}
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	editorContextBounds(t, m, projectMenuRecentRefs[0])

	history := local.recentProjects
	_, remoteSession := newPencodeTestLauncherWithHistory(t, history)
	backend := newPencodeBackend(t)
	profile := connection.Profile{SSH: remote.Target{Host: "recent-device"}, Directory: filepath.ToSlash(t.TempDir())}
	remoteSession.ConfigureConnection(func(context.Context, connection.Profile, func(string)) (*client.Client, error) {
		return backend, nil
	}, profile)
	remoteModel := remoteSession.active.model
	remoteModel.pollConnection()
	waitConnection(t, remoteModel)
	waitProjectPicker(t, remoteModel)
	if err := awaitFileIO(t, remoteModel); err != nil {
		t.Fatal(err)
	}
	languageInteractionStep(t, app)

	var got [2]pencodeRecentProject
	for _, access := range m.fontResources.Query[htmlui.Component[pencodeProjectMenuRecentProps, struct{}]]() {
		props := access.Get().Props
		for i := range got {
			if props.Model == m && props.Ref == projectMenuRecentRefs[i] {
				got[i] = props.Entry
			}
		}
	}
	if got[0].Path != profile.Directory || !got[0].Profile.SameHost(profile) || got[1].Path != localPath || !local.LocalWindow() {
		t.Fatalf("local menu did not show both projects in order: %+v", got)
	}
	if stored := LoadRecentProjects(filepath.Dir(history.file)); stored.count != len(got) || stored.entries[0] != got[0] || stored.entries[1] != got[1] {
		t.Fatal("shared history did not persist both projects in order")
	}
}

func TestRecentProjectsReconnectsSSHBeforeOpening(t *testing.T) {
	app, session := newPencodeTestApp(t)
	m := session.active.model
	m.discardProject(m.activeProjectState())
	for range 3 {
		if err := app.Modules().UpdateFrame(1.0 / 60); err != nil {
			t.Fatal(err)
		}
		if err := app.Modules().Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	m = session.active.model
	backend := newPencodeBackend(t)
	profile := connection.Profile{Name: "测试设备", SSH: remote.Target{Host: "recent-device"}}
	entry := pencodeRecentProject{Path: filepath.ToSlash(t.TempDir()), Profile: profile}
	entry.prepare()
	calls := 0
	session.ConfigureConnection(func(_ context.Context, got connection.Profile, _ func(string)) (*client.Client, error) {
		calls++
		if got.SSH != profile.SSH {
			return nil, fmt.Errorf("unexpected SSH profile: %+v", got)
		}
		return backend, nil
	}, connection.Profile{})
	t.Cleanup(session.Close)
	m.openRecentProject(entry)
	waitConnection(t, m)
	waitProjectPicker(t, m)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || m.backend != backend || m.projectPath != entry.Path || session.connection.picker.open {
		t.Fatal("SSH history did not connect and open its exact directory")
	}
	if newest := session.recentProjects.entries[0]; newest.Path != entry.Path || newest.Profile.SSH != profile.SSH {
		t.Fatal("SSH project was recorded against the wrong device")
	}
	m.discardProject(m.activeProjectState())
	local := pencodeRecentProject{Path: filepath.ToSlash(t.TempDir())}
	var opened []string
	session.SetWindowOpener(func(paths []string, target connection.Profile) error {
		if target.Remote() {
			t.Fatal("local history requested a remote window")
		}
		opened = paths
		return nil
	})
	m.openRecentProject(local)
	if calls != 1 || m.backend != backend || !slices.Equal(opened, []string{local.Path}) || len(m.projects) != 0 {
		t.Fatal("opening local history in an empty remote window did not dispatch to a local window")
	}
}
