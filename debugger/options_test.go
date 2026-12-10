package debugger

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/pencode-labs/pencode/internal/languagetool"
)

func TestAdapterDefaultsAndProjectOverrides(t *testing.T) {
	options, err := languagetool.ParseOptions(json.RawMessage(`{
		"args": ["--log"],
		"launch": {
			"cwd": "${workspaceFolder}",
			"program": "${file}",
			"stopOnEntry": true,
			"env": {"SHARED": "host", "EXTRA": "value"},
			"args": ["host"]
		},
		"attach": {"localfs": true}
	}`), true)
	if err != nil {
		t.Fatal(err)
	}
	config := Config{Adapter: "Delve", Request: "launch", Configuration: json.RawMessage(`{"args":[],"env":{"SHARED":null},"stopOnEntry":false}`)}
	resolved, err := config.WithDefaults(options, "/project")
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = resolved.ResolveFile("/project/main.go")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"args":[],"cwd":"/project","env":{"EXTRA":"value","SHARED":null},"program":"/project/main.go","stopOnEntry":false}`
	if string(resolved.Configuration) != want || !reflect.DeepEqual(resolved.AdapterCommand("").Args, []string{"--log"}) {
		t.Fatalf("unexpected launcher: %+v", resolved)
	}
	config.Request, config.Address, config.Configuration = "attach", "127.0.0.1:2345", json.RawMessage(`{}`)
	resolved, err = config.WithDefaults(options, "/project")
	if err != nil || string(resolved.Configuration) != `{"localfs":true}` || resolved.Args != nil {
		t.Fatalf("unexpected TCP attach defaults: %+v, %v", resolved, err)
	}
}
