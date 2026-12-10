package workbench

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/lsp"
	"github.com/pencode-labs/pencode/peb"
	"github.com/pencode-labs/pencode/protocol"
)

func TestActiveToolSettingsOpenProjectOptions(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	app, model, _, input := languageInteractionFixture(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	model.settings.LanguageServers = map[string]string{"php": "phpactor"}
	model.settings.ServerPaths = map[string]string{"intelephense": executable, "phpactor": executable}
	model.settings.DebugAdapterPaths = map[string]string{"Delve": executable}
	other := model.activeProjectState()
	if err := loadProjectAndWait(t, model, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	project := model.activeProjectState()

	for _, tc := range []struct{ nav, language, tool, name string }{
		{"language-servers", "php", "phpactor", ".pencode/lsp/phpactor.json"},
		{"debug-adapters", "go", "Delve", ".pencode/dap/Delve.json"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			click := func(id string) {
				t.Helper()
				editorContextClick(t, app, model, input, id)
			}
			chooseTool := func() {
				t.Helper()
				model.settingsOpen = true
				markPencodeRootDirtyByModel(model.fontResources, model)
				languageInteractionStep(t, app)
				click("settings-" + tc.nav + "-nav")
				for deadline := time.Now().Add(5 * time.Second); model.builtinTools.cancel != nil; {
					if time.Now().After(deadline) {
						t.Fatal("tool detection timed out")
					}
					languageInteractionStep(t, app)
				}
				row, _ := model.fontResources.HTMLNode(model.surface, "language-choice-"+tc.language)
				if expanded, _ := row.Attribute("aria-expanded"); expanded != "true" {
					click("language-choice-" + tc.language)
				}
			}
			clickConfigure := func(want string) {
				t.Helper()
				click("language-tool-configure-" + tc.tool)
				if err := awaitFileIO(t, model); err != nil {
					t.Fatal(err)
				}
				if file := model.activeFile(); model.settingsOpen || file == nil || file.Path != tc.name || file.content() != want {
					t.Fatalf("expected %s with %q in the editor (status %q)", tc.name, want, model.status)
				}
				data, err := os.ReadFile(filepath.Join(project.Path, tc.name))
				if err != nil || string(data) != want {
					t.Fatalf("project configuration contains %q, want %q (%v)", data, want, err)
				}
			}

			chooseTool()
			if tc.language == "php" {
				otherTool, ok := model.fontResources.HTMLNode(model.surface, "language-tool-configure-intelephense")
				if _, hidden := otherTool.Attribute("hidden"); !ok || !hidden {
					t.Fatal("inactive language server has a visible Configure button")
				}
			}
			clickConfigure("{}\n")
			if _, err := os.Stat(filepath.Join(other.Path, tc.name)); !os.IsNotExist(err) {
				t.Fatalf("unexpected configuration in the other project: %v", err)
			}

			model.closeProjectTab(project, tc.name)
			resourceTestWrite(t, project, tc.name, "")
			chooseTool()
			clickConfigure("")
		})
	}
}

func TestProjectLanguageOptionsProcess(t *testing.T) {
	if !slices.Contains(os.Args, "pencode-project-lsp-options") {
		return
	}
	conn := lsp.NewConn(os.Stdin, os.Stdout, nil, func(_ context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "initialize":
			var request struct {
				Options json.RawMessage `json:"initializationOptions"`
			}
			if err := json.Unmarshal(params, &request); err != nil {
				return nil, err
			}
			return map[string]any{"capabilities": map[string]any{
				"fixtureOptions": request.Options,
				"fixtureArgs":    os.Args[slices.Index(os.Args, "pencode-project-lsp-options")+1:],
			}}, nil
		case "exit":
			os.Exit(0)
		}
		return nil, nil
	})
	<-conn.Done()
	os.Exit(0)
}

func TestProjectLanguageOptionsReload(t *testing.T) {
	model, project, _ := languageTestModel(t)
	defer model.closeLanguageServers()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const id = "builtin/go/gopls"
	model.importLanguageServers([]extensions.LanguageServer{{LocalID: "gopls", LanguageServer: peb.LanguageServer{
		ID: id, Command: executable, Label: "Fixture", LanguageID: "go",
		Args:                  []string{"-test.run=^TestProjectLanguageOptionsProcess$", "--", "pencode-project-lsp-options"},
		Selectors:             []peb.DocumentSelector{{Match: peb.FileSuffix, Pattern: ".go"}},
		InitializationOptions: `{"builtin":true}`,
	}}})
	const name = ".pencode/lsp/gopls.json"
	key := pencodeLanguageKey{root: project.Path, id: id}
	wait := func() *pencodeLanguageSession {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			model.pollLanguageServers(nil)
			if session := model.languages.sessions[key]; session != nil {
				if session.failed {
					t.Fatal(model.status)
				}
				if session.client != nil {
					return session
				}
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("language server did not start")
		return nil
	}
	resourceTestWrite(t, project, name, `{"args":["first"],"initializationOptions":{"project":1}}`)
	before := wait()
	if got := before.client.Capabilities; string(got["fixtureArgs"]) != `["first"]` || string(got["fixtureOptions"]) != `{"builtin":true,"project":1}` {
		t.Fatalf("initial project options not sent: %v", got)
	}
	resourceTestWrite(t, project, name, `{"initializationOptions":{"project":2}}`)
	model.distributeFileChanges(project, []protocol.FileEvent{{Path: name}}, false)
	after := wait()
	if got := string(after.client.Capabilities["fixtureOptions"]); after == before || !strings.Contains(got, `"project":2`) {
		t.Fatalf("language server did not reload configuration: %s", got)
	}
}
