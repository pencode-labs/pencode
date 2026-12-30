package workbench

import (
	"context"
	"encoding/json"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/dap"
	"github.com/pencode-labs/pencode/debugger"
	"github.com/pencode-labs/pencode/output"
	"github.com/pencode-labs/pencode/peb"
)

func waitDebugConfigs(t *testing.T, m *workspaceModel) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for m.debug.loading {
		m.pollDebugger(nil)
		if time.Now().After(deadline) {
			t.Fatal("debug configuration load timed out")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestDebugConfigsRequireExplicitLaunchers(t *testing.T) {
	for _, filename := range []string{"main.go", "index.php"} {
		t.Run(filename, func(t *testing.T) {
			m, p := resourceTestModel(t)
			t.Cleanup(m.closeDebugger)
			resourceTestWrite(t, p, filename, "source")
			openProjectFile(p, filename)
			m.syncActiveProjectFields()
			m.startDebug()
			waitDebugConfigs(t, m)
			if len(m.debug.configs) != 0 || len(m.debug.options) != 0 || m.debug.session != nil || m.debug.startPending || m.debug.loading {
				t.Fatalf("missing config supplied a launcher or retried: %+v", m.debug)
			}
			if _, err := os.Stat(filepath.Join(p.Path, ".pencode")); !os.IsNotExist(err) {
				t.Fatal("loading missing config created files", err)
			}
			if allocs := testing.AllocsPerRun(50, func() { m.pollDebugger(nil) }); allocs != 0 {
				t.Fatal("idle empty debugger allocated", allocs)
			}
		})
	}
}

func TestDebugRemoteAttachFromProjectJSON(t *testing.T) {
	m, p := resourceTestModel(t)
	t.Cleanup(m.closeDebugger)
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	deadline := time.Now().Add(5 * time.Second)
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	resourceTestWrite(t, p, pencodeDebugConfigPath, `[{
		"label":"remote", "adapter":"Example", "request":"attach", "host":"127.0.0.1", "port":`+port+`,
		"configuration":{"port":9003,"target":9007199254740993}
	}]`)
	resourceTestWrite(t, p, ".pencode/dap/Example.json", `{"attach":{"port":9000,"cwd":"${workspaceFolder}"}}`)
	m.startDebug()
	waitDebugConfigs(t, m)
	conn, err := listener.Accept()
	if err != nil {
		t.Fatalf("adapter connection: %v (%s)", err, m.debug.message)
	}
	requests := make(chan dap.Message, 2)
	peer := dap.New(conn, nil, func(_ context.Context, command string, args json.RawMessage) (any, error) {
		requests <- dap.Message{Command: command, Arguments: args}
		return struct{}{}, nil
	})
	defer peer.Close()
	for _, command := range []string{"initialize", "attach"} {
		select {
		case msg := <-requests:
			if msg.Command != command {
				t.Fatalf("received %q, want %q", msg.Command, command)
			}
			var args map[string]json.RawMessage
			if err := json.Unmarshal(msg.Arguments, &args); err != nil {
				t.Fatal(err)
			}
			if command == "initialize" && string(args["adapterID"]) != `"Example"` {
				t.Fatalf("incorrect adapter identity: %s", msg.Arguments)
			}
			cwd, _ := json.Marshal(p.Path)
			if command == "attach" && (len(args) != 3 || string(args["port"]) != "9003" || string(args["target"]) != "9007199254740993" || string(args["cwd"]) != string(cwd)) {
				t.Fatalf("incorrect attach arguments: %s", msg.Arguments)
			}
		case <-time.After(time.Until(deadline)):
			t.Fatalf("timed out waiting for %s", command)
		}
	}
}

func TestDebugAddLauncherOpensProjectConfig(t *testing.T) {
	m, p := resourceTestModel(t)
	t.Cleanup(m.closeDebugger)
	m.debugEvent(nil, "debug-add", "")
	m.debugEvent(nil, "debug-template:edit", "")
	waitDebugConfigs(t, m)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	f := m.activeFile()
	if f == nil || f.Path != ".pencode/debug.json" || f.content() != "[]\n" || len(m.debug.configs) != 0 {
		t.Fatalf("add did not open an empty project config: %+v", f)
	}
	config := `[{"label":"PHP","adapter":"Xdebug","request":"launch","configuration":{"port":9003,"cwd":"${workspaceFolder}"}}]`
	m.updateActiveContent(config)
	// Reopening the add entry must retain unsaved editor content.
	m.debugEvent(nil, "debug-add", "")
	m.debugEvent(nil, "debug-template:edit", "")
	waitDebugConfigs(t, m)
	if m.activeFile() != f || f.content() != config || !f.Dirty {
		t.Fatal("add overwrote the existing config buffer")
	}
	if err := saveFileAndWait(t, m, p.Path, f); err != nil {
		t.Fatal(err)
	}
	m.debugEvent(nil, "debug-reload", "")
	waitDebugConfigs(t, m)
	if len(m.debug.configs) != 1 || m.debug.configs[0].Adapter != "Xdebug" || len(m.debug.options) != 3 || m.debug.message != "" {
		t.Fatalf("saved launcher did not replace the empty list: %+v", m.debug)
	}
	data, err := os.ReadFile(filepath.Join(p.Path, f.Path))
	if err != nil || string(data) != config {
		t.Fatal("launcher file was not saved verbatim", string(data), err)
	}
}

func TestDebugInvalidConfigsRemainEditable(t *testing.T) {
	m, p := resourceTestModel(t)
	t.Cleanup(m.closeDebugger)
	resourceTestWrite(t, p, ".pencode/debug.json", "invalid json")
	m.debugEvent(nil, "debug-add", "")
	m.debugEvent(nil, "debug-template:edit", "")
	waitDebugConfigs(t, m)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	if m.activeFile() == nil || m.activeFile().content() != "invalid json" || m.debug.message == "" || len(m.debug.configs) != 0 {
		t.Fatal("invalid config was overwritten or could not be opened")
	}
}

func TestDebugReloadClearsRemovedLaunchers(t *testing.T) {
	m, p := resourceTestModel(t)
	t.Cleanup(m.closeDebugger)
	resourceTestWrite(t, p, ".pencode/debug.json", `[{"label":"PHP","adapter":"Xdebug","request":"launch","configuration":{}}]`)
	m.loadDebugConfigs()
	waitDebugConfigs(t, m)
	if len(m.debug.configs) != 1 {
		t.Fatal("project launcher missing")
	}
	for _, content := range []string{"[]", "invalid json"} {
		resourceTestWrite(t, p, ".pencode/debug.json", content)
		m.loadDebugConfigs()
		waitDebugConfigs(t, m)
		m.startDebug()
		if len(m.debug.configs) != 0 || len(m.debug.options) != 0 || m.debug.session != nil || m.debug.loading || m.debug.startPending {
			t.Fatalf("stale launcher retained after %q: %+v", content, m.debug)
		}
	}
}

func TestDebugProjectSwitchCancelsPendingLaunch(t *testing.T) {
	m, p := resourceTestModel(t)
	t.Cleanup(m.closeDebugger)
	resourceTestWrite(t, p, ".pencode/debug.json", `[{"label":"PHP","adapter":"Xdebug","request":"launch","configuration":{}}]`)
	next := &pencodeProject{Path: t.TempDir(), Files: make(map[string]*openFile)}
	attachPencodeProject(t, next, p.backend)
	m.projects = append(m.projects, next)
	m.startDebug()
	m.activateProject(next)
	m.pollDebugger(nil)
	waitDebugConfigs(t, m)
	if m.bottom.active != pencodePanelClosed || m.debug.configProject != nil || len(m.debug.configs) != 0 || len(m.debug.options) != 0 || m.debug.startPending || m.debug.session != nil {
		t.Fatalf("switching project retained a launcher or pending start: %+v", m.debug)
	}
}

func TestDebugBreakpointsTrackEditsUndoAndClosedFiles(t *testing.T) {
	m, p := resourceTestModel(t)
	text := "package main\n// 中文🙂\nfunc main() {}\n"
	resourceTestWrite(t, p, "main.go", text)
	openProjectFile(p, "main.go")
	m.syncActiveProjectFields()
	m.toggleDebugBreakpoint(nil, 3)
	check := func(line int) {
		t.Helper()
		bps := m.debugBreakpointSnapshot(p)[filepath.Join(p.Path, "main.go")]
		if len(bps) != 1 || bps[0].Line != line {
			t.Fatalf("breakpoints: %+v, want line %d", bps, line)
		}
	}
	check(3)
	m.updateActiveContent("// inserted\n" + text)
	check(4)
	m.undoActiveContent(nil)
	check(3)
	m.redoActiveContent(nil)
	check(4)
	if err := saveFileAndWait(t, m, p.Path, m.activeFile()); err != nil {
		t.Fatal(err)
	}
	m.closeProjectTab(p, "main.go")
	check(4)
	openProjectFile(p, "main.go")
	m.syncActiveProjectFields()
	m.toggleDebugBreakpoint(nil, 4)
	if len(m.debugBreakpointSnapshot(p)[filepath.Join(p.Path, "main.go")]) != 0 {
		t.Fatal("removing final breakpoint did not retain empty replacement")
	}
}

func TestDebugBreakpointsFollowDirectoryRenameAndDeletion(t *testing.T) {
	m, p := resourceTestModel(t)
	resourceTestWrite(t, p, "src/main.go", "package main\nfunc main() {}\n")
	openProjectFile(p, "src/main.go")
	m.syncActiveProjectFields()
	m.toggleDebugBreakpoint(nil, 2)
	m.closeProjectTab(p, "src/main.go")
	m.fileContext = pencodeFileContext{project: p, path: "src", directory: true, dialog: "rename", name: "lib"}
	if err := fileDialogAndWait(t, m); err != nil {
		t.Fatal(err)
	}
	bps := m.debugBreakpointSnapshot(p)
	if len(bps) != 1 || len(bps[filepath.Join(p.Path, "lib/main.go")]) != 1 || bps[filepath.Join(p.Path, "lib/main.go")][0].Line != 2 {
		t.Fatalf("renaming a closed file lost its breakpoint: %+v", bps)
	}
	m.debugRows()
	if len(m.debug.rows) != 1 || m.debug.rows[0].label != "lib/main.go" {
		t.Fatalf("breakpoint list did not follow rename: %+v", m.debug.rows)
	}
	m.fileContext = pencodeFileContext{project: p, path: "lib", paths: []string{"lib"}, directory: true, dialog: "delete"}
	if err := fileDialogAndWait(t, m); err != nil {
		t.Fatal(err)
	}
	m.debugRows()
	if len(p.debugBreakpoints) != 0 || len(m.debug.rows) != 0 {
		t.Fatal("deleting a directory retained breakpoints")
	}
}

func TestDebugPanelAndGutterInteractions(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	t.Cleanup(m.closeDebugger)
	world := m.fontResources
	press := func(key input.KeyCode) {
		state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: key})
		state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: key})
		languageInteractionStep(t, app)
	}
	field := world.Mut[engineui.TextField](m.editor.control)
	field.Caret, field.Anchor = 0, 0
	press(input.KeyF9)
	project, file := m.activeProjectState(), m.activeFile()
	if bps := project.debugBreakpoints[file.Path]; len(bps) != 1 || bps[0].line != 1 {
		t.Fatalf("F9: %+v", bps)
	}
	if len(m.editor.debugPaint.dots) != 1 {
		t.Fatalf("breakpoint dot not painted: %d", len(m.editor.debugPaint.dots))
	}
	if allocs := testing.AllocsPerRun(50, func() { m.editor.debugPaint.sync(world, m) }); allocs != 0 {
		t.Fatalf("warm breakpoint paint allocated: %g", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() { m.pollDebugger(world) }); allocs != 0 {
		t.Fatalf("idle debugger allocated: %g", allocs)
	}
	press(input.KeyF9)
	if len(project.debugBreakpoints[file.Path]) != 0 {
		t.Fatal("F9 did not clear breakpoint")
	}
	editorContextClick(t, app, m, state, "status-debug")
	deadline := time.Now().Add(5 * time.Second)
	for m.debug.loading {
		languageInteractionStep(t, app)
		if time.Now().After(deadline) {
			t.Fatal("debug configuration load timed out")
		}
		time.Sleep(time.Millisecond)
	}
	if len(m.debug.configs) != 0 || len(m.debug.options) != 0 || m.bottom.active != pencodePanelDebug {
		t.Fatalf("debug panel not loaded: %+v", m.debug)
	}
	for _, ref := range []string{"debug-add", "debug-reload", "debug-pane"} {
		editorContextBounds(t, m, ref)
	}
	pane, add := editorContextBounds(t, m, "debug-pane"), editorContextBounds(t, m, "debug-add")
	if math.Abs(float64(add.X+add.Width/2-pane.X-pane.Width/2)) > 1 || add.Y+add.Height > pane.Y+pane.Height {
		t.Fatalf("launcher action outside empty state: pane=%v button=%v", pane, add)
	}
	hidden := func(ref string) {
		t.Helper()
		node, ok := world.HTMLNode(m.surface, ref)
		if bounds, visible := node.Bounds(); !ok || visible && bounds.Width > 0 && bounds.Height > 0 {
			t.Fatalf("expected %s to be hidden, got %+v", ref, bounds)
		}
	}
	for _, ref := range []string{"debug-config", "debug-start", "debug-stop", "debug-columns", "debug-expression"} {
		hidden(ref)
	}
	press(input.KeyF5)
	if m.debug.loading || m.debug.startPending || m.debug.session != nil || m.debug.message != "" {
		t.Fatal("F5 with no launchers attempted to start or reload the debugger")
	}
	resourceTestWrite(t, project, ".pencode/debug.json", `[{"label":"PHP","adapter":"Xdebug","request":"launch","configuration":{"port":9003}},{"label":"PHP attach","adapter":"Xdebug","request":"attach","configuration":{}}]`)
	editorContextClick(t, app, m, state, "debug-reload")
	for m.debug.loading {
		languageInteractionStep(t, app)
		if time.Now().After(deadline) {
			t.Fatal("debug configuration reload timed out")
		}
		time.Sleep(time.Millisecond)
	}
	if len(m.debug.configs) != 2 || m.debug.configs[0].Adapter != "Xdebug" {
		t.Fatalf("project launchers not loaded: %+v", m.debug.configs)
	}
	hidden("debug-add")
	hidden("debug-reload")
	hidden("debug-expression")
	editorContextBounds(t, m, "debug-start")
	selector, _ := world.HTMLControl(m.surface, "debug-config")
	control, ok := world.Get[htmlui.Control](selector)
	if !ok || len(control.Options) != 4 || control.Options[0].Label != "PHP" || control.Options[2].Value != "add" || control.Options[3].Value != "reload" || control.Disabled || m.debug.message != "" {
		t.Fatalf("launcher did not replace the placeholder: %+v", control)
	}
	m.debug.view = debugger.Snapshot{Revision: 1, ThreadID: 1, FrameID: 10, Threads: []dap.Thread{{ID: 1, Name: "main"}, {ID: 2, Name: "worker"}}, Frames: []dap.StackFrame{{ID: 10, Name: "main", Source: dap.Source{Path: `C:\src\main.go`}, Line: 42}}}
	markPencodeRootDirtyByModel(world, m)
	languageInteractionStep(t, app)
	checkThreads := func(want int) {
		t.Helper()
		count := 0
		for _, row := range m.debug.rows {
			if row.slot == "debug-threads" {
				count++
			}
		}
		if count != want {
			t.Fatalf("thread rows = %d, want %d", count, want)
		}
		editorContextBounds(t, m, "debug-row:frame:10")
	}
	checkThreads(0)
	if m.debug.threadName != "main" || m.debug.location != "main.go:42" {
		t.Fatal("missing active thread or source location", m.debug.threadName, m.debug.location)
	}
	editorContextClick(t, app, m, state, "debug-toggle-threads")
	checkThreads(2)
	editorContextBounds(t, m, "debug-row:thread:1")
	editorContextClick(t, app, m, state, "debug-toggle-threads")
	checkThreads(0)
	m.debug.output = "console output"
	markPencodeRootDirtyByModel(world, m)
	languageInteractionStep(t, app)
	editorContextClick(t, app, m, state, "debug-clear")
	if m.debug.output != "" {
		t.Fatal("clear console button did not clear output")
	}
	m.debugEvent(world, "debug-config", "1")
	markPencodeRootDirtyByModel(world, m)
	languageInteractionStep(t, app)
	if m.debug.selected != 1 {
		t.Fatal("configuration selection lost")
	}
	// Click the dedicated breakpoint margin; normal line-number clicks stay free.
	gutter := editorContextBounds(t, m, "editor-gutter")
	text := world.Mut[scene.Text2D](m.editor.text)
	transform, _ := world.Get[scene.UITransform](m.editor.text)
	x, y := float64(gutter.X+8), float64(gutter.Y+transform.Translation.Y.Value+text.LineHeight/2)
	state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
	languageInteractionStep(t, app)
	state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x, Y: y})
	languageInteractionStep(t, app)
	if len(project.debugBreakpoints[file.Path]) != 1 {
		t.Fatal("gutter click did not add breakpoint")
	}
	bp := "debug-bp:" + file.Path + ":1"
	editorContextBounds(t, m, bp)
	editorContextClick(t, app, m, state, "debug-toggle-breakpoints")
	hidden(bp)
	editorContextClick(t, app, m, state, "debug-toggle-breakpoints")
	editorContextBounds(t, m, bp)
	if m.debug.breakpointCount != "1" {
		t.Fatal("unexpected breakpoint count", m.debug.breakpointCount)
	}
}

func TestDebugColumnResize(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	t.Cleanup(m.closeDebugger)
	resourceTestWrite(t, m.activeProjectState(), pencodeDebugConfigPath, `[{"label":"PHP","adapter":"Xdebug","request":"launch","configuration":{}}]`)
	editorContextClick(t, app, m, state, "status-debug")
	waitDebugConfigs(t, m)
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	width := func(id string) float32 { return editorContextBounds(t, m, id).Width }
	for _, zoom := range []int{100, 150} {
		m.setZoom(m.fontResources, zoom)
		languageInteractionStep(t, app)
		languageInteractionStep(t, app)
		for _, ref := range []string{"debug-stack", "debug-output"} {
			handle := editorContextBounds(t, m, ref+"-resize")
			before, middle := width(ref), width("debug-values")
			scale := float64(zoom) / 100
			x, y := float64(handle.X+handle.Width/2)*scale, float64(handle.Y+handle.Height/2)*scale
			delta := float64(24)
			if ref == "debug-output" {
				delta = -delta
			}
			state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
			if zoom == 100 {
				languageInteractionStep(t, app)
			}
			state.Enqueue(input.Event{Kind: input.EventMouseMove, X: x + delta*scale, Y: y})
			state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x + delta*scale, Y: y})
			languageInteractionStep(t, app)
			languageInteractionStep(t, app)
			want := min(float32(24), middle-min(float32(160), width("debug-columns")*.22))
			if m.resize.target != pencodeResizeNone || math.Abs(float64(width(ref)-before-want)) > 1 || math.Abs(float64(middle-width("debug-values")-want)) > 1 {
				t.Fatalf("%s at %d%%: pane %g -> %g, variables %g -> %g", ref, zoom, before, width(ref), middle, width("debug-values"))
			}
		}
	}
}

func TestDebugVariableAliasesHaveUniqueRows(t *testing.T) {
	m := &workspaceModel{}
	m.debug.view = debugger.Snapshot{Revision: 1, Scopes: []dap.Scope{{Name: "locals", VariablesReference: 1}}, Variables: map[int][]dap.Variable{1: {{Name: "a", VariablesReference: 2}, {Name: "b", VariablesReference: 2}}, 2: {{Name: "child", Type: "int", Value: "1"}}}}
	m.debug.expanded = map[int]bool{2: true}
	m.debugRows()
	seen := make(map[string]bool)
	for _, row := range m.debug.rows {
		if seen[row.ref] {
			t.Fatal("duplicate variable row", row.ref)
		}
		if row.label == "child" && row.typeName != "int" {
			t.Fatal("variable type missing", row)
		}
		seen[row.ref] = true
	}
	if len(m.debug.rows) != 5 {
		t.Fatal("alias children missing", len(m.debug.rows))
	}
	if allocations := testing.AllocsPerRun(100, m.debugRows); allocations != 0 {
		t.Fatal("warm variable rows allocated", allocations)
	}
}

func TestDebugEvaluationRowsExpandAndClear(t *testing.T) {
	var store output.Store
	channel := store.Channel("debug")
	m := &workspaceModel{}
	m.debug.session = &debugger.Session{Output: channel}
	m.debug.view = debugger.Snapshot{
		Revision: 1,
		Scopes:   []dap.Scope{{Name: "locals", VariablesReference: 1}},
		Variables: map[int][]dap.Variable{
			1: {{Name: "opts", Value: "Options", VariablesReference: 2}},
			2: {{Name: "nested", Value: "Nested", VariablesReference: 3}},
			3: {{Name: "debug", Value: "true"}},
		},
		Evaluations: []dap.Variable{{Name: "opts", Value: "Options", Type: "Options", VariablesReference: 2}, {Name: "value", Value: "42"}},
	}
	m.debugRows()
	if !m.debugEvent(nil, "debug-row:evaluation:2:eval:0", "") {
		t.Fatal("evaluation expansion event was not handled")
	}
	m.debugRows()
	if !m.debugEvent(nil, "debug-row:variable:3:eval:0:0", "") {
		t.Fatal("nested evaluation expansion event was not handled")
	}
	m.debugRows()
	seen := make(map[string]bool)
	consoleRows := 0
	for _, row := range m.debug.rows {
		if seen[row.ref] {
			t.Fatal("evaluation and variable rows share a key", row.ref)
		}
		seen[row.ref] = true
		if row.slot == "debug-evaluations" {
			consoleRows++
			if row.label == "debug" && (row.depth != 2 || row.detail != "true") {
				t.Fatal("nested value rendered incorrectly", row)
			}
		}
	}
	if consoleRows != 4 {
		t.Fatal("missing nested or scalar evaluation rows", consoleRows)
	}
	if allocations := testing.AllocsPerRun(100, m.debugRows); allocations != 0 {
		t.Fatal("warm evaluation rows allocated", allocations)
	}
	m.debugEvent(nil, "debug-row:evaluation:2:eval:0", "")
	m.debugRows()
	for _, row := range m.debug.rows {
		if row.slot == "debug-evaluations" && row.depth > 0 {
			t.Fatal("collapsed evaluation retained child rows")
		}
	}
	_, _ = channel.Write([]byte("old output"))
	m.debug.output = "old output"
	m.debugEvent(nil, "debug-clear", "")
	m.debugRows()
	if m.debug.output != "" || len(m.debug.view.Evaluations) != 0 {
		t.Fatal("clearing console retained evaluation rows")
	}
}

func TestDebugWorkbenchWithDelve(t *testing.T) {
	dlv := os.Getenv("PENCODE_TEST_DLV")
	if dlv == "" {
		var err error
		dlv, err = exec.LookPath("dlv")
		if err != nil {
			t.Skip("Delve is not installed")
		}
	}
	app, m, _, state := languageInteractionFixture(t)
	t.Cleanup(m.closeDebugger)
	p := m.activeProjectState()
	text := "package main\nimport \"fmt\"\nfunc main() {\n value := 40; opts := struct{ Debug bool }{true}; _ = opts\n value += 2\n fmt.Println(value)\n}\n"
	m.updateActiveContent(text)
	if err := saveFileAndWait(t, m, p.Path, m.activeFile()); err != nil {
		t.Fatal(err)
	}
	resourceTestWrite(t, p, "go.mod", "module workbenchdebugfixture\ngo 1.27.0\n")
	config, _ := json.Marshal(map[string]any{"program": p.Path, "cwd": p.Path, "mode": "debug"})
	launchers, err := json.Marshal([]debugger.Config{{Label: "Fixture", Adapter: "Delve", Command: dlv, Request: "launch", Configuration: config}})
	if err != nil {
		t.Fatal(err)
	}
	resourceTestWrite(t, p, pencodeDebugConfigPath, string(launchers))
	m.toggleDebugBreakpoint(nil, 5)
	m.startDebug()
	deadline := time.Now().Add(90 * time.Second)
	wait := func(line int, value string) {
		t.Helper()
		for {
			languageInteractionStep(t, app)
			if m.debug.view.State == debugger.Failed {
				t.Fatalf("Delve: %s\n%s", m.debug.view.Error, m.debug.output)
			}
			ready := m.debug.view.State == debugger.Stopped && m.debug.view.FrameID != 0
			if ready {
				ready = false
				for _, frame := range m.debug.view.Frames {
					if frame.ID == m.debug.view.FrameID && frame.Line == line {
						ready = true
					}
				}
			}
			found := false
			for _, vars := range m.debug.view.Variables {
				for _, variable := range vars {
					if variable.Name == "value" && variable.Value == value {
						found = true
					}
				}
			}
			if ready && found {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("debug timeout: %+v\n%s", m.debug.view, m.debug.output)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	wait(5, "40")
	if allocs := testing.AllocsPerRun(50, func() { m.editor.debugPaint.sync(m.fontResources, m) }); allocs != 0 {
		t.Fatalf("warm execution paint allocated: %g", allocs)
	}
	if m.bottom.active != pencodePanelDebug {
		t.Fatal("stopped session did not open debugger")
	}
	editorContextBounds(t, m, "debug-row:frame:"+strconv.Itoa(m.debug.view.FrameID))
	for _, ref := range []string{"debug-expression", "debug-continue", "debug-stop", "debug-next"} {
		editorContextBounds(t, m, ref)
	}
	if m.debug.location != "main.go:5" {
		t.Fatal("incorrect paused location", m.debug.location)
	}
	stop, status, closeButton := editorContextBounds(t, m, "debug-stop"), editorContextBounds(t, m, "debug-status"), editorContextBounds(t, m, "panel-close")
	if status.X < stop.X+stop.Width || status.X+status.Width > closeButton.X+1 {
		t.Fatalf("overlapping debug toolbar controls: stop=%v status=%v close=%v", stop, status, closeButton)
	}
	for _, ref := range []string{"debug-row:scope:", "debug-leaf:"} {
		found := false
		for _, row := range m.debug.rows {
			if strings.HasPrefix(row.ref, ref) {
				found = true
			}
		}
		if !found {
			t.Fatal("missing rows", ref)
		}
	}
	if m.editor.debugPaint.execution == 0 {
		t.Fatal("execution line not painted")
	}
	m.debug.expression = "opts"
	markPencodeRootDirtyByModel(m.fontResources, m)
	languageInteractionStep(t, app)
	editorContextClick(t, app, m, state, "debug-evaluate")
	for len(m.debug.view.Evaluations) == 0 {
		languageInteractionStep(t, app)
		if time.Now().After(deadline) {
			t.Fatal("struct evaluation timed out")
		}
		time.Sleep(time.Millisecond)
	}
	result := m.debug.view.Evaluations[0]
	if result.VariablesReference <= 0 {
		t.Fatal("struct evaluation cannot be expanded", result)
	}
	editorContextClick(t, app, m, state, "debug-row:evaluation:"+strconv.Itoa(result.VariablesReference)+":eval:0")
	for {
		languageInteractionStep(t, app)
		found := false
		for _, row := range m.debug.rows {
			if row.slot == "debug-evaluations" && row.label == "Debug" && row.detail == "true" {
				editorContextBounds(t, m, row.ref)
				found = true
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("struct children not rendered: %+v", m.debug.rows)
		}
		time.Sleep(time.Millisecond)
	}
	editorContextClick(t, app, m, state, "debug-clear")
	if len(m.debug.view.Evaluations) != 0 || m.debug.output != "" {
		t.Fatal("console clear retained output or evaluations")
	}
	editorContextClick(t, app, m, state, "debug-expression")
	state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyEnter})
	state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyEnter})
	for len(m.debug.view.Evaluations) == 0 {
		languageInteractionStep(t, app)
		if time.Now().After(deadline) {
			t.Fatal("Enter did not evaluate the expression")
		}
		time.Sleep(time.Millisecond)
	}
	state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyF10})
	state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyF10})
	languageInteractionStep(t, app)
	wait(6, "42")
	if m.debug.location != "main.go:6" {
		t.Fatal("location did not follow step", m.debug.location)
	}
	m.debugEvent(m.fontResources, "debug-stop", "")
	for m.debug.view.State != debugger.Ended {
		languageInteractionStep(t, app)
		if time.Now().After(deadline) {
			t.Fatal("stop did not complete")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if visible, _ := m.fontResources.Get[scene.Visibility](m.editor.debugPaint.execution); visible.Visible {
		t.Fatal("execution line retained after stop")
	}
	editorContextBounds(t, m, "debug-start")
	if m.debug.location != "" {
		t.Fatal("location retained after stop", m.debug.location)
	}
}

func TestDebugTemplatesGenerateAndAppendProjectJSON(t *testing.T) {
	for _, opened := range []bool{false, true} {
		t.Run(strconv.FormatBool(opened), func(t *testing.T) {
			m, p := resourceTestModel(t)
			t.Cleanup(m.closeDebugger)
			m.debugEvent(nil, "debug-add", "")
			if !m.debug.adding {
				t.Fatal("add did not offer registered templates")
			}
			if _, err := os.Stat(filepath.Join(p.Path, ".pencode")); !os.IsNotExist(err) {
				t.Fatal("opening template picker wrote files", err)
			}
			m.debugEvent(nil, "debug-template:0", "")
			waitDebugConfigs(t, m)
			if err := awaitFileIO(t, m); err != nil {
				t.Fatal(err)
			}
			f := m.activeFile()
			if f == nil || f.Path != pencodeDebugConfigPath || f.Dirty || !strings.Contains(f.content(), "${workspaceFolder}") || len(m.debug.configs) != 1 || m.debug.session != nil || m.debug.adding {
				t.Fatalf("template was not written and opened for editing: file=%+v debug=%+v", f, m.debug)
			}
			var entries []json.RawMessage
			if err := json.Unmarshal([]byte(f.content()), &entries); err != nil {
				t.Fatal(err)
			}
			// Extra fields and other adapter entries must survive appending.
			config := `[{"label":"Other","adapter":"Other","request":"attach","configuration":{"cwd":"${workspaceFolder}"},"custom":true}]`
			m.updateActiveContent(config)
			if err := saveFileAndWait(t, m, p.Path, f); err != nil {
				t.Fatal(err)
			}
			waitDebugConfigs(t, m)
			if !opened {
				m.closeProjectTab(p, pencodeDebugConfigPath)
			}
			m.debugEvent(nil, "debug-add", "")
			m.debugEvent(nil, "debug-template:0", "")
			waitDebugConfigs(t, m)
			if err := awaitFileIO(t, m); err != nil {
				t.Fatal(err)
			}
			waitDebugConfigs(t, m)
			f = m.activeFile()
			data, err := os.ReadFile(filepath.Join(p.Path, pencodeDebugConfigPath))
			if err != nil || f.content() != string(data) || f.Dirty || len(m.debug.configs) != 2 || !strings.Contains(string(data), `"custom": true`) || !strings.Contains(string(data), "${workspaceFolder}") || m.debug.session != nil {
				t.Fatalf("append lost configuration or failed to save: file=%+v configs=%+v err=%v", f, m.debug.configs, err)
			}
			m.updateActiveContent(f.content() + " ")
			before := f.content()
			m.debugEvent(nil, "debug-add", "")
			m.debugEvent(nil, "debug-template:0", "")
			if f.content() != before || !f.Dirty || m.debug.message == "" {
				t.Fatal("template overwrote unsaved editor content")
			}
			unchanged, err := os.ReadFile(filepath.Join(p.Path, pencodeDebugConfigPath))
			if err != nil || string(unchanged) != string(data) {
				t.Fatal("unsaved config changed on disk", err)
			}
		})
	}
}

func TestDebugTemplatesInvalidConfigAndExtensionRemoval(t *testing.T) {
	m, p := resourceTestModel(t)
	t.Cleanup(m.closeDebugger)
	adapter := peb.DebugAdapter{ID: "Example", Templates: `[{"label":"Example","adapter":"Example","request":"launch","configuration":{}}]`}
	m.importDebugTemplates("example", []peb.DebugAdapter{adapter})
	m.importDebugTemplates("example", []peb.DebugAdapter{adapter})
	if len(m.extensionDebugTemplates) != 1 {
		t.Fatal("reimport duplicated templates")
	}
	resourceTestWrite(t, p, pencodeDebugConfigPath, "invalid json")
	m.debugEvent(nil, "debug-add", "")
	m.debugEvent(nil, "debug-template:"+strconv.Itoa(len(builtinDebugTemplates)), "")
	waitDebugConfigs(t, m)
	if err := awaitFileIO(t, m); err != nil {
		t.Fatal(err)
	}
	if m.activeFile() == nil || m.activeFile().content() != "invalid json" || m.debug.message == "" {
		t.Fatal("invalid file was replaced or was not editable")
	}
	m.debugEvent(nil, "debug-add", "")
	m.removeDebugTemplates("extensions/example/")
	if len(m.extensionDebugTemplates) != 0 || len(m.debugTemplateRows) != len(builtinDebugTemplates)+1 || m.debug.adding {
		t.Fatal("unloaded extension retained templates")
	}
}

func TestDebugTemplateMenuOpensFromButton(t *testing.T) {
	app, m, _, state := languageInteractionFixture(t)
	t.Cleanup(m.closeDebugger)
	editorContextClick(t, app, m, state, "status-debug")
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for m.debug.loading || m.fileIO != nil && len(m.fileIO.pending) != 0 {
			languageInteractionStep(t, app)
			if time.Now().After(deadline) {
				t.Fatal("debug file operation timed out")
			}
			time.Sleep(time.Millisecond)
		}
	}
	wait()
	before := editorContextBounds(t, m, "debug-add")
	editorContextClick(t, app, m, state, "debug-add")
	menu := editorContextBounds(t, m, "debug-template-menu")
	root := editorContextBounds(t, m, "pencode-root")
	want := []string{"Go: 当前项目", "Go: 包测试", "Go: 远程附加", "PHP: 当前文件", "PHP: 监听 Xdebug", "Python: 当前文件", "Dart: 当前文件", "C#: 启动程序集", "LLDB: 启动可执行文件", "JavaScript / TypeScript: Firefox 网页", "Bash: 当前脚本", "Ruby: 附加 rdbg", "DAP: 远程附加"}
	if !m.debug.adding || len(m.debugTemplateRows) != len(want)+1 {
		t.Fatal("button did not open template menu")
	}
	for i, label := range want {
		if got := m.debugTemplateRows[i].label; got != label {
			t.Fatalf("template %d = %q, want %q", i, got, label)
		}
	}
	if menu.X < root.X || menu.Y < root.Y || menu.X+menu.Width > root.X+root.Width || menu.Y+menu.Height > root.Y+root.Height {
		t.Fatalf("menu escaped viewport: menu=%+v root=%+v", menu, root)
	}
	if after := editorContextBounds(t, m, "debug-add"); after != before {
		t.Fatalf("menu moved toolbar: before=%+v after=%+v", before, after)
	}
	if _, exists := m.fontResources.HTMLNode(m.surface, "debug-template"); exists {
		t.Fatal("extra template selector remains")
	}
	editorContextBounds(t, m, "debug-template:0")
	editorContextBounds(t, m, "debug-template:edit")
	editorContextClick(t, app, m, state, "debug-template:0")
	wait()
	if m.debug.adding || m.activeFile() == nil || m.activeFile().Path != pencodeDebugConfigPath || len(m.debug.configs) != 1 {
		t.Fatal("menu selection did not write and open template")
	}
	choose := func(value string) {
		t.Helper()
		control, _ := m.fontResources.HTMLControl(m.surface, "debug-config")
		editorContextClick(t, app, m, state, "debug-config")
		languageInteractionStep(t, app)
		clicked := false
		for entity, item := range m.fontResources.Query[engineui.SelectorItem]() {
			row := item.Ref()
			if row.Owner != control || row.Index < 0 || m.fontResources.Ref[htmlui.Control](control).Options[row.Index].Value != value {
				continue
			}
			matrix := m.fontResources.Ref[scene.UIGlobalTransform](entity).Matrix
			x, y := float64(matrix[12]+8), float64(matrix[13]+8)
			state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
			state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x, Y: y})
			clicked = true
			break
		}
		if !clicked {
			t.Fatal("missing launch menu action", value)
		}
		languageInteractionStep(t, app)
		if value == "add" {
			selector, _ := m.fontResources.Get[htmlui.Control](control)
			if !m.debug.adding || selector.Selected != 0 {
				t.Fatal("launcher action changed the active configuration", selector.Selected)
			}
		}
	}
	choose("add")
	if allocs := testing.AllocsPerRun(50, func() { m.updateDebugTemplateMenu(m.fontResources, state) }); allocs != 0 {
		t.Fatal("idle template menu allocated", allocs)
	}
	press := func(key input.KeyCode) {
		state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: key})
		state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: key})
		languageInteractionStep(t, app)
	}
	press(input.KeyDown)
	if m.debug.templateIndex != 1 {
		t.Fatal("arrow key did not select menu row")
	}
	m.debugEvent(m.fontResources, "debug-config", "add")
	if !m.debug.adding || m.debug.templateIndex != 1 {
		t.Fatal("repeated launcher action interrupted template navigation")
	}
	for range len(want) - 1 {
		press(input.KeyDown)
	}
	press(input.KeyEnter)
	wait()
	if m.debug.adding || len(m.debug.configs) != 1 {
		t.Fatal("manual edit menu action appended a template")
	}
	choose("add")
	press(input.KeyEscape)
	if m.debug.adding {
		t.Fatal("Escape did not dismiss menu")
	}
	choose("add")
	editorContextClick(t, app, m, state, "debug-toggle-breakpoints")
	if m.debug.adding {
		t.Fatal("outside click did not dismiss menu")
	}
	choose("reload")
	wait()
	if m.debug.adding || len(m.debug.configs) != 1 {
		t.Fatal("failed to reload configuration from launch menu")
	}
	if allocs := testing.AllocsPerRun(50, func() { m.pollDebugger(nil) }); allocs != 0 {
		t.Fatal("idle debugger allocated", allocs)
	}
}
