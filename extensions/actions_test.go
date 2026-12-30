package extensions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pencode-labs/pencode/output"
	"github.com/pencode-labs/pencode/peb"
)

func TestActionHelperProcess(t *testing.T) {
	if os.Args[len(os.Args)-1] != "peb-action-helper" {
		return
	}
	_ = peb.Log(output.Info, "extension startup")
	var publisher *peb.ActionPublisher
	var lastFiles peb.FileChanges
	action := peb.Action{ID: "run", Text: "Run", Location: peb.StatusBar}
	if slices.Contains(os.Args, "peb-bad-icon") {
		action.Icon = "resources/broken.svg"
	}
	contributions := peb.Contributions{Actions: []peb.Action{action}}
	if slices.Contains(os.Args, "peb-relative-language") {
		contributions.Settings = []peb.Setting{{ID: "argument", Label: "Argument", Default: []byte(`"default argument"`)}}
		contributions.LanguageServers = []peb.LanguageServer{{
			ID: "relative", Label: "Relative", LanguageID: "fixture", Command: "bin/helper" + filepath.Ext(os.Args[0]),
			Args:      []string{"-test.run=^TestRemoteLanguageHelperProcess$", "--", "${setting:argument}", "pencode-language-helper"},
			Selectors: []peb.DocumentSelector{{Match: peb.FileSuffix, Pattern: ".fixture"}},
		}}
	}
	err := peb.ServeExtension(os.Stdin, os.Stdout, contributions, peb.Handlers{
		Lifecycle: func(event peb.LifecycleEvent) (peb.LifecycleReply, error) {
			if event.ProjectPath == "/fail" {
				return peb.LifecycleReply{}, errors.New("lifecycle fixture failure")
			}
			return peb.LifecycleReply{Message: fmt.Sprintf("%d:%s", event.Kind, event.ProjectPath)}, nil
		},
		FileChanges: func(changes peb.FileChanges) error {
			lastFiles = changes
			if publisher != nil {
				action.Text = changes.Root + ":" + changes.Files[0].Path
				return publisher.Update(action)
			}
			return nil
		},
		NewEditor: func(context.Context) func(peb.EditorMessage) (peb.EditorReply, error) {
			return func(peb.EditorMessage) (peb.EditorReply, error) {
				if len(lastFiles.Files) == 0 {
					return peb.EditorReply{}, nil
				}
				value := lastFiles.Root + ":" + lastFiles.Files[0].Path
				return peb.EditorReply{Content: &value}, nil
			}
		},
		ActivateActions: func(_ context.Context, p *peb.ActionPublisher) {
			publisher = p
			_ = peb.Log(output.Debug, "action activated")
			action.Text = "Ready"
			_ = p.Update(action)
		},
		Action: func(c peb.ActionContext) error {
			_ = peb.Log(output.Warn, "action clicked")
			if c.Path == "/exit-with-stderr" {
				fmt.Fprint(os.Stderr, strings.Repeat("x", 8192), "\nlast line before exit")
				os.Exit(2)
			}
			action.Text = c.Path
			if err := publisher.Update(action); err != nil {
				return err
			}
			return publisher.Remove(action.ID)
		},
		UIEvent: func(event peb.UIEvent) error {
			if event.Event.Ref == "stream-test" {
				return publisher.Show(peb.UI{ID: "stream", Title: "Stream", Kind: peb.EditorTab, View: &peb.EditorView{
					HTML:   `<main><section data-ref="history" data-pencode-region>` + strings.Repeat("history", 100) + `</section><section data-ref="tail" data-pencode-region><p>` + event.Event.Value + `</p></section><textarea data-ref="prompt">draft</textarea></main>`,
					Events: []peb.EditorBinding{{Ref: "prompt", Kind: "input"}},
				}})
			}
			return publisher.Show(peb.UI{ID: "models", Title: "Models", Kind: peb.ContextMenu, Anchor: event.Event.Value})
		},
	})
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestActionSessionReconstructsPatchesBeforeResources(t *testing.T) {
	backend, _ := actionFixture(t)
	bundle, err := Load(context.Background(), backend, "test")
	if err != nil {
		t.Fatal(err)
	}
	session := bundle.Actions.Start("", nil, nil)
	defer session.Close()
	for i, value := range []string{"first", "second", "second"} {
		event := peb.UIEvent{ID: "stream", Event: peb.EditorEvent{Kind: "click", Ref: "stream-test", Value: value}}
		if i == 2 {
			event.Event.Kind = "resync"
		}
		if !session.SubmitUI(event) {
			t.Fatal("request rejected")
		}
		timer := time.NewTimer(5 * time.Second)
		var ui *peb.UI
		for ui == nil {
			select {
			case result, ok := <-session.Results:
				if !ok || result.Err != nil {
					t.Fatalf("session failed: %+v", result)
				}
				ui = result.UI
			case <-timer.C:
				t.Fatal("stream update timed out")
			}
		}
		timer.Stop()
		if ui.Patch != nil || ui.View == nil || ui.ViewVersion != uint32(min(i+1, 2)) || !strings.Contains(ui.View.HTML, "<p>"+value+"</p>") || !strings.Contains(ui.View.HTML, `id="pencode-extension-ui/test/stream/control-prompt"`) {
			t.Fatalf("raw transport base was lost during resource preparation: %+v", ui)
		}
	}
}

func TestActionSessionUIAnchors(t *testing.T) {
	backend, _ := actionFixture(t)
	bundle, err := Load(context.Background(), backend, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		anchor string
		valid  bool
	}{
		{"", true},
		{"run", true},
		{"ui:composer#model-settings", true},
		{"ui:composer#model/Fixture", true},
		{"ui:composer#@peb-focus-0", true},
		{"../run", false},
		{"ui:../composer#model-settings", false},
		{"ui:#model-settings", false},
		{"ui:composer#", false},
		{"ui:composer", false},
	} {
		t.Run(tc.anchor, func(t *testing.T) {
			session := bundle.Actions.Start("", nil, nil)
			defer session.Close()
			if !session.SubmitUI(peb.UIEvent{ID: "composer", Event: peb.EditorEvent{Kind: "click", Ref: "model-settings", Value: tc.anchor}}) {
				t.Fatal("UI event rejected")
			}
			deadline := time.After(5 * time.Second)
			for {
				select {
				case result, ok := <-session.Results:
					if !ok {
						t.Fatal("session closed without a result")
					}
					if result.Err != nil {
						if tc.valid || !result.Fatal || !errors.Is(result.Err, peb.ErrProtocol) {
							t.Fatalf("unexpected session error: %+v", result)
						}
						return
					}
					if result.UI != nil {
						if !tc.valid || result.UI.ID != "models" || result.UI.Anchor != tc.anchor {
							t.Fatalf("unexpected UI: %+v", result.UI)
						}
						return
					}
				case <-deadline:
					t.Fatal("UI update timed out")
				}
			}
		})
	}
}

func TestActionSessionLiveUpdateClickAndClose(t *testing.T) {
	backend, _ := actionFixture(t)
	var logs output.Store
	updated := make(chan struct{}, 1)
	logs.SetWake(func() {
		select {
		case updated <- struct{}{}:
		default:
		}
	})
	bundle, err := Load(output.WithStore(context.Background(), &logs), backend, "test")
	if err != nil {
		t.Fatal(err)
	}
	extension := bundle.Actions
	session := extension.Start("", nil, nil)
	defer session.Close()
	receive := func() ActionResult {
		t.Helper()
		select {
		case result, ok := <-session.Results:
			if !ok || result.Err != nil {
				t.Fatalf("session closed or failed: %+v", result)
			}
			return result
		case <-time.After(10 * time.Second):
			t.Fatal("action update timed out")
			return ActionResult{}
		}
	}
	result := receive()
	if result.Change.Action.ID != "extensions/test/run" || result.Change.Action.Text != "Ready" {
		t.Fatal(result)
	}
	if !session.Submit(peb.ActionContext{ID: "run", Path: "/project/main.go"}) {
		t.Fatal("click rejected")
	}
	result = receive()
	if result.Change.Action.Text != "/project/main.go" {
		t.Fatal(result)
	}
	result = receive()
	if !result.Change.Remove || result.Change.Action.ID != "extensions/test/run" {
		t.Fatal(result)
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for _, line := range []string{"extension startup", "action activated", "action clicked"} {
		for {
			text, _ := extension.Output.Snapshot()
			if strings.Contains(text, line) {
				break
			}
			select {
			case <-updated:
			case <-deadline.C:
				t.Fatalf("missing live stderr %q: %q", line, text)
			}
		}
	}
	session.Close()
	select {
	case <-session.Done:
	case <-time.After(5 * time.Second):
		t.Fatal("action session did not close")
	}
}
func TestActionResourcesAndValidation(t *testing.T) {
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, "resources"), 0755); err != nil {
		t.Fatal(err)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><path fill="currentColor" d="M0 0h16v16H0z"/></svg>`)
	if err := os.WriteFile(filepath.Join(directory, "resources", "run.svg"), svg, 0644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	a := peb.Action{ID: "run", Text: "Run", Icon: "resources/run.svg", Location: peb.TitleBarRight, IconColor: "#ff0000"}
	bundle, err := loadBundle(root.FS(), "test", peb.Contributions{Actions: []peb.Action{a}})
	if err != nil || bundle.Actions == nil || bundle.Actions.Actions[0].Icon != "peb://test/resources/run.svg" || len(bundle.Icons) != 1 {
		t.Fatal(bundle, err)
	}
	for _, modify := range []func(*peb.Action){
		func(a *peb.Action) { a.ID = "../escape" }, func(a *peb.Action) { a.Icon = "../run.svg" },
		func(a *peb.Action) { a.Icon = "run.svg" }, func(a *peb.Action) { a.Color = "red;display:none" },
		func(a *peb.Action) { a.Location = 99 }, func(a *peb.Action) { a.Text = "" },
	} {
		invalid := a
		modify(&invalid)
		if _, err := loadBundle(root.FS(), "test", peb.Contributions{Actions: []peb.Action{invalid}}); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
	if _, err := loadBundle(root.FS(), "test", peb.Contributions{Actions: []peb.Action{a, a}}); err == nil {
		t.Fatal("accepted duplicate action")
	}
	bundle, err = loadBundle(root.FS(), "test", peb.Contributions{ActionService: true})
	if err != nil || bundle.Actions == nil {
		t.Fatal("empty live provider was lost", err)
	}
}

func TestExtensionStderrSurvivesProcessExit(t *testing.T) {
	backend, _ := actionFixture(t)
	var logs output.Store
	wake := make(chan struct{}, 1)
	logs.SetWake(func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	host := Start(backend, nil, &logs)
	defer host.Close()
	result := <-host.Results
	if result.Err != nil || result.Bundle == nil {
		t.Fatalf("load: %+v", result)
	}
	defer result.Bundle.Close()
	extension := result.Bundle.Actions
	session := extension.Start("", nil, nil)
	defer session.Close()
	if ready := <-session.Results; ready.Err != nil || ready.Change.Action.Text != "Ready" {
		t.Fatalf("activate: %+v", ready)
	}
	// Opening another view replays the runtime history on that view's stream.
	// The window-wide feed must see the original writes only once.
	view, err := extension.remote.OpenProcess(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	if !session.Submit(peb.ActionContext{ID: "run", Path: "/exit-with-stderr"}) {
		t.Fatal("action rejected")
	}
	deadline := time.After(5 * time.Second)
	select {
	case <-session.Done:
	case <-deadline:
		t.Fatal("extension did not exit")
	}
	channel := logs.Channel("extensions")
	for {
		text, _ := channel.Snapshot()
		if strings.HasSuffix(text, "[test] last line before exit") {
			want := "[test] [INFO] extension startup\n[test] [INFO] extension startup\n[test] [DEBUG] action activated\n[test] [WARN] action clicked\n[test] " + strings.Repeat("x", 8192) + "\n[test] last line before exit"
			if text != want {
				t.Fatalf("unexpected registration or runtime stderr: %q", text[:min(len(text), 150)])
			}
			var stream output.Stream
			stream.Read(channel)
			records := slices.Collect(stream.Records)
			if records[2].Level != output.Debug || records[3].Level != output.Warn || records[3].Message != "[test] action clicked" {
				t.Fatalf("extension diagnostics lost their level or owner: %+v", records[2:4])
			}
			return
		}
		select {
		case <-wake:
		case <-deadline:
			t.Fatalf("lost last stderr bytes, received %d bytes", len(text))
		}
	}
}

func TestExtensionRegistrationCapturesOutput(t *testing.T) {
	backend, _ := actionFixture(t)
	var logs output.Store
	_, err := Load(output.WithStore(context.Background(), &logs), backend, "test")
	if err != nil {
		t.Fatal(err)
	}
	text, _ := logs.Channel("Extension: test").Snapshot()
	if !strings.Contains(text, "extension startup") {
		t.Fatalf("missing registration stderr: %q", text)
	}
}

func TestOpenWithActionResourcesAndAssociations(t *testing.T) {
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, "resources"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "resources", "preview.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><path d="M0 0h16v16H0z"/></svg>`), 0644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	a := peb.Action{ID: "preview", Text: "Preview", Location: peb.OpenWith, Icon: "resources/preview.svg", Selectors: []peb.DocumentSelector{{Match: peb.FileSuffix, Pattern: ".tsx"}}}
	bundle, err := loadBundle(root.FS(), "test", peb.Contributions{Actions: []peb.Action{a}})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Actions != nil || len(bundle.Editors) != 1 || bundle.Editors[0].ID != "extensions/test/preview" || bundle.Editors[0].LocalID != "preview" || bundle.Editors[0].Icon != "peb://test/resources/preview.svg" || len(bundle.Icons) != 1 {
		t.Fatalf("incorrect view registration: %+v", bundle)
	}
	for _, rule := range []peb.DocumentSelector{{Match: peb.FolderName, Pattern: "docs"}, {Match: peb.FileSuffix, Pattern: "."}, {Match: peb.FileName, Pattern: ".."}, {Match: peb.FileSuffix, Pattern: "md"}, {Match: peb.FileName, Pattern: "a\x00b"}, {Match: peb.FileName, Pattern: "../README"}} {
		invalid := a
		invalid.Selectors = []peb.DocumentSelector{rule}
		if _, err := loadBundle(root.FS(), "test", peb.Contributions{Actions: []peb.Action{invalid}}); err == nil {
			t.Fatalf("accepted invalid association: %+v", rule)
		}
	}
	a.Selectors = nil
	if _, err := loadBundle(root.FS(), "test", peb.Contributions{Actions: []peb.Action{a}}); err == nil {
		t.Fatal("accepted open-with action with no associations")
	}
}

func TestActionSessionLifecycleRepliesKeepTokens(t *testing.T) {
	backend, _ := actionFixture(t)
	bundle, err := Load(context.Background(), backend, "test")
	if err != nil {
		t.Fatal(err)
	}
	session := bundle.Actions.Start("", nil, nil)
	defer session.Close()
	events := [...]peb.LifecycleEvent{{Kind: peb.WindowClosing}, {Kind: peb.ProjectClosing, ProjectPath: "/fail"}, {Kind: peb.ProjectClosed, ProjectPath: "/project"}}
	for i, event := range events {
		if !session.SubmitLifecycle(event, uint64(i+10)) {
			t.Fatal("lifecycle request rejected")
		}
	}
	deadline := time.After(5 * time.Second)
	for i, event := range events {
		for {
			select {
			case result, ok := <-session.Results:
				if !ok || result.Err != nil {
					t.Fatalf("session failed: %+v", result)
				}
				if result.Lifecycle == nil {
					continue
				}
				if result.Token != uint64(i+10) {
					t.Fatal("reply lost request token", result.Token)
				}
				want := fmt.Sprintf("%d:%s", event.Kind, event.ProjectPath)
				if i == 1 {
					want = "扩展未能完成关闭检查：lifecycle fixture failure"
				}
				if result.Lifecycle.Message != want {
					t.Fatal("wrong lifecycle reply", result.Lifecycle)
				}
			case <-deadline:
				t.Fatal("lifecycle reply timed out")
			}
			break
		}
	}
}
