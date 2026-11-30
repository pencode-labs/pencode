package extensions

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRemoteExtensionUpdateStopsRuntimeInAnotherWindow(t *testing.T) {
	_, fixtures := actionFixture(t)
	source := filepath.Join(fixtures, "test")
	target := t.TempDir()
	updater := extensionBackend(t, target)
	_, installed, err := Install(t.Context(), updater, source)
	if err != nil {
		t.Fatal(err)
	}
	defer installed.Close()
	other := extensionBackend(t, target)
	previous, err := Load(t.Context(), other, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer previous.Close()
	session := previous.Actions.Start("", nil, nil)
	defer session.Close()
	select {
	case result := <-session.Results:
		if result.Err != nil || result.Change.Action.Text != "Ready" {
			t.Fatal(result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("old extension did not activate in the other window")
	}

	changeFixtureManifest(t, source, func(manifest *Manifest) { manifest.Version = "2.0.0" })
	item, bundle, err := install(t.Context(), updater, source, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer bundle.Close()
	if item.Version != "2.0.0" {
		t.Fatal(item)
	}
	select {
	case <-session.Done:
	case <-time.After(5 * time.Second):
		t.Fatal("update did not stop the old extension in the other window")
	}
	updated := bundle.Actions.Start("", nil, nil)
	defer updated.Close()
	select {
	case result := <-updated.Results:
		if result.Err != nil || result.Change.Action.Text != "Ready" {
			t.Fatal(result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("updated extension did not activate")
	}
}
