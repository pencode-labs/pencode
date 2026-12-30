package workbench

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/syntax"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/lsp"
	"github.com/pencode-labs/pencode/peb"
)

func scanGraph(t testing.TB, r sourceRepository, revision string, scope graphScope, launches ...languageLaunch) *codeGraph {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	r.Context = ctx
	g := &codeGraph{selected: -1, scope: scope, revision: revision}
	b := graphScan{sourceRepository: r, project: r.Root, revision: revision, scope: scope, launches: launches, output: make(chan graphDelta)}
	done := make(chan struct{})
	go func() { defer close(done); b.run() }()
	for {
		select {
		case d := <-b.output:
			if d.err != nil {
				t.Fatal(d.err)
			}
			if d.paused {
				t.Fatal("unexpectedly large graph")
			}
			g.merge(d)
			if d.done {
				<-done
				return g
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestCodeGraphChooseChanges(t *testing.T) {
	r := sourceTestRepository(t)
	const name = "resources/main.go"
	sourceTestWrite(t, r, name, "package demo\nfunc Before() {}\n")
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	sourceTestWrite(t, r, name, "package demo\nfunc After() {}\n")
	sourceTestWrite(t, r, "a.go", "package demo\nfunc A() {}\n")
	sourceTestWrite(t, r, "b.bin", "\x00")
	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", name)
	app, m, _, state := languageInteractionFixture(t)
	sourceWait(t, app, m)
	m.languages.servers = nil
	click := func(ref string) { t.Helper(); editorContextClick(t, app, m, state, ref) }
	click("code-graph")
	tab := m.sourceState().activeTab()
	g := tab.graph
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for g.output != nil && time.Now().Before(deadline) {
			languageInteractionStep(t, app)
			time.Sleep(time.Millisecond)
		}
		languageInteractionStep(t, app)
		if g.output != nil || g.message != "" {
			t.Fatalf("graph not ready %q", g.message)
		}
	}
	wait()
	if g.picker == nil || g.picker.count != 0 || len(g.cards) != 0 || g.skipped != 0 || !slices.Equal(g.options, []string{"a.go", "b.bin", name}) {
		t.Fatalf("expected only paths before confirmation, got %v, %d cards, %d skipped", g.options, len(g.cards), g.skipped)
	}
	if g.picker.entries[0].Path != "resources" || !g.picker.entries[0].IsDir || g.picker.entries[1].Depth != 1 {
		t.Fatalf("expected the same folder-first order as the sidebar, got %+v", g.picker.entries)
	}
	dialog := editorContextBounds(t, m, "cg-picker")
	viewport := editorContextBounds(t, m, "pencode-root")
	if !m.sourceState().modal() || dialog.Width >= viewport.Width || dialog.Height >= viewport.Height ||
		math.Abs(float64(dialog.X+dialog.Width/2-viewport.X-viewport.Width/2)) > 1 ||
		math.Abs(float64(dialog.Y+dialog.Height/2-viewport.Y-viewport.Height/2)) > 1 {
		t.Fatalf("expected a centered modal, got %+v in %+v", dialog, viewport)
	}
	click("cg-pick:2")
	state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyLeftShift})
	click("cg-pick:1")
	state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyLeftShift})
	languageInteractionStep(t, app)
	// Tree order is resources/main.go, a.go, b.bin, unlike the path-sorted options.
	if g.picker.count != 3 {
		t.Fatalf("Shift click did not follow tree order: %v", g.picker.selected)
	}
	row, _ := m.fontResources.HTMLNode(m.surface, "cg-pick:0")
	if class, _ := row.Attribute("class"); class != "pencode-tree-row selected" {
		t.Fatalf("expected full-row selection, got %q", class)
	}
	click("cg-pick:0")
	click("cg-pick:1")
	click("cg-folder:0")
	languageInteractionStep(t, app)
	if bounds := editorContextBounds(t, m, "cg-picker"); bounds != dialog {
		t.Fatalf("folding moved the picker: %+v -> %+v", dialog, bounds)
	}
	if _, visible := m.fontResources.HTMLNode(m.surface, "cg-pick:2"); visible || g.picker.count != 1 {
		t.Fatal("folding must hide the file and preserve its selection")
	}
	click("cg-folder:0")
	languageInteractionStep(t, app)
	if _, visible := m.fontResources.HTMLNode(m.surface, "cg-pick:2"); !visible || !g.picker.selected[2] {
		t.Fatal("expanding lost the selected file")
	}
	click("cg-picker-only")
	languageInteractionStep(t, app)
	toggle, _ := m.fontResources.HTMLNode(m.surface, "cg-picker-only")
	if pressed, _ := toggle.Attribute("aria-pressed"); pressed != "true" {
		t.Fatal("expected the file filter to be a pressed button")
	}
	click("cg-apply")
	wait()
	if !g.scope.only || len(g.cards) != 1 || g.cards[0].file.path != name || g.skipped != 0 {
		t.Fatalf("selection not applied: %v", g.scope)
	}
	click("cg-in")
	languageInteractionStep(t, app)
	x, y, scale := g.x, g.y, g.scale
	card := editorContextBounds(t, m, "cg-node-0")
	click("cg-files")
	if bounds := editorContextBounds(t, m, "cg-node-0"); bounds != card {
		t.Fatal("opening the picker replaced or moved the graph")
	}
	click("cg-pick:0")
	click("cg-picker-only")
	state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyEscape})
	state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyEscape})
	languageInteractionStep(t, app)
	if m.sourceState().modal() || g.picker != nil || !g.scope.only || len(g.scope.paths) != 1 || x != g.x || y != g.y || scale != g.scale {
		t.Fatal("Escape must discard pending changes without resetting the graph")
	}
	click("cg-files")
	click("cg-pick:0")
	click("cg-cancel")
	if g.picker != nil || len(g.scope.paths) != 1 || len(g.cards) != 1 {
		t.Fatal("cancel discarded the previous graph")
	}
	click("cg-files")
	click("cg-pick:0")
	click("cg-apply")
	wait()
	// The new file has separate package and function changes on one card.
	if len(g.cards) != 2 || len(g.changes) != 3 || g.skipped != 0 || !slices.Equal(g.scope.paths, []string{"a.go", name}) {
		t.Fatalf("expected two selected files, got %v, %d changes, %d skipped", g.scope.paths, len(g.changes), g.skipped)
	}
	sourceTestWrite(t, r, "new.go", "package demo\nfunc New() {}\n")
	click("cg-refresh")
	wait()
	if len(g.cards) != 2 || len(g.options) != 4 || g.scope.contains("new.go") {
		t.Fatal("refresh included a new unselected path")
	}
	sourceTestWrite(t, r, name, "package demo\nfunc Before() {}\n")
	click("cg-refresh")
	wait()
	if g.picker == nil || g.picker.count != 1 || !g.picker.selected[0] || len(g.cards) != 0 {
		t.Fatal("refresh should ask again when a selected change disappears")
	}
	click("cg-dismiss")
	if m.sourceState().modal() || m.sourceState().activeTab() == tab {
		t.Fatal("dismiss should leave no empty graph tab")
	}
}

func TestCodeGraphCardIconTheme(t *testing.T) {
	m := &workspaceModel{}
	g := codeGraph{selected: -1, width: 1500, height: 400, scale: 1}
	g.merge(graphDelta{nodes: []graphNode{
		{file: &graphFile{path: "src/Controller.PHP", rows: []graphLine{{number: 1}}}},
		{file: &graphFile{path: "docker/Dockerfile", rows: []graphLine{{number: 1}}}, column: 1},
	}})
	var view sourceVNodeView
	check := func(php, docker string) {
		t.Helper()
		view.reset()
		g.renderPlane(m, &view)
		cards := view.nodes()[0].Children
		if len(cards) != 2 {
			t.Fatalf("got %d cards", len(cards))
		}
		for i, want := range []string{php, docker} {
			header := cards[i].Children[0].Children
			if len(header) < 2 || header[0].Tag != "img" || header[1].Text != g.cards[i].name ||
				!slices.ContainsFunc(header[0].Attributes, func(a htmlui.VNodeAttribute) bool {
					return a.Name == "src" && a.Value == want
				}) {
				t.Fatalf("wrong card header for %s: %+v", want, header)
			}
		}
	}
	check("icons/file-text.svg", "icons/file-text.svg")
	m.fileIcons = &pencodeFileIcons{
		suffixes: map[string]string{".php": "extension:php.svg"},
		names:    map[string]string{"dockerfile": "extension:docker.svg"},
	}
	check("extension:php.svg", "extension:docker.svg")
}

func TestCodeGraphPickerWindow(t *testing.T) {
	g := &codeGraph{options: make([]string, 2000)}
	for i := range g.options {
		g.options[i] = fmt.Sprintf("src/file-%04d.go", i)
	}
	g.chooseFiles(false)
	p := g.picker
	tab := &sourceTab{graph: g}
	m := &workspaceModel{}
	p.action(m, tab, "pick:1")
	p.setWindow(-1500*pencodeTreeRowHeight, 500)
	p.action(m, tab, "pick:1500")
	var view sourceVNodeView
	render := func() {
		view.reset()
		g.renderPicker(m, &view)
		view.nodes()
	}
	render()
	if len(view.clicks) > 40 || !slices.Contains(view.clicks, "cg-pick:1500") || slices.Contains(view.clicks, "cg-pick:1") {
		t.Fatalf("wrong virtualized files %v", view.clicks)
	}
	p.setWindow(0, 500)
	render()
	if !p.selected[1] || !p.selected[1500] || p.count != 2 {
		t.Fatal("scrolling lost the selection")
	}
	p.pick(g.options, 1, true)
	if p.count != 1500 || !p.selected[500] || p.selected[0] || p.selected[1501] {
		t.Fatalf("reverse range across virtualized rows selected %d files", p.count)
	}
}

func TestCodeGraphPickerFoldedRange(t *testing.T) {
	g := &codeGraph{options: []string{"a/x", "b/y", "b/z", "c/w"}, scope: graphScope{paths: []string{"b/y"}}}
	g.chooseFiles(false)
	p := g.picker
	p.pick(g.options, 0, false)
	p.action(nil, &sourceTab{graph: g}, "folder:2")
	p.pick(g.options, 3, true)
	if p.count != 3 || !slices.Equal(p.selected, []bool{true, true, false, true}) {
		t.Fatalf("range changed hidden files: %v", p.selected)
	}
	p.action(nil, &sourceTab{graph: g}, "folder:2")
	p.pick(g.options, 2, true)
	if p.count != 4 {
		t.Fatalf("unexpected selection after expanding: %v", p.selected)
	}
}

func TestCodeGraphCommitFileSelection(t *testing.T) {
	r := sourceTestRepository(t)
	sourceTestWrite(t, r, "checkout.go", "package demo\nfunc Checkout() { Total() }\n")
	sourceTestWrite(t, r, "pricing.go", "package demo\nfunc Total() { Tax() }\n")
	sourceTestWrite(t, r, "tax.go", "package demo\nfunc Tax() {}\n")
	sourceTestWrite(t, r, "go.mod", "module example.com/selectfiles\n\ngo 1.26.0\n")
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	hash := sourceTestGit(t, r, "rev-parse", "HEAD")
	pick := scanGraph(t, r, hash, graphScope{})
	if pick.picker == nil || len(pick.options) != 4 || len(pick.cards) != 0 {
		t.Fatalf("expected commit picker, got %v", pick.options)
	}
	command, err := exec.LookPath("gopls")
	if err != nil {
		t.Skip("gopls unavailable")
	}
	launch := languageLaunch{server: extensions.LanguageServer{LanguageServer: peb.LanguageServer{
		Command: command, LanguageID: "go", Selectors: []peb.DocumentSelector{{Match: peb.FileSuffix, Pattern: ".go"}},
	}}}
	selected := graphScope{paths: []string{"checkout.go", "pricing.go"}, only: true}
	g := scanGraph(t, r, hash, selected, launch)
	if len(g.cards) != 2 || len(g.edges) != 1 || len(g.columns[0]) != 2 {
		t.Fatalf("expected only the selected pair, got %v, %d links", g.files, len(g.edges))
	}
	selected.only = false
	g = scanGraph(t, r, hash, selected, launch)
	if len(g.cards) != 3 || len(g.columns[0]) != 2 || len(g.edges) != 2 || g.cards[g.files["tax.go"]].column != 1 {
		t.Fatalf("expected tax.go as a callee only, got %v, %d links", g.files, len(g.edges))
	}
}

func BenchmarkCodeGraphChangedFiles(b *testing.B) {
	r := sourceTestRepository(b)
	scope := graphScope{paths: make([]string, 12)}
	body := strings.Repeat("\tsum += value // accumulate\n", 120)
	for i := range scope.paths {
		name := fmt.Sprintf("file%02d.go", i)
		scope.paths[i] = name
		sourceTestWrite(b, r, name, fmt.Sprintf("package demo\nfunc F%d(value int) int {\n\tsum := 0\n%s\treturn sum\n}\n", i, body))
	}
	b.ReportAllocs()
	for b.Loop() {
		if g := scanGraph(b, r, "", scope); len(g.cards) != len(scope.paths) || g.skipped != 0 {
			b.Fatalf("got %d cards, %d skipped", len(g.cards), g.skipped)
		}
	}
}

func TestCodeGraphSeedOrder(t *testing.T) {
	r := sourceTestRepository(t)
	scope := graphScope{fromFiles: true, paths: make([]string, 9)}
	for i := range scope.paths {
		name := fmt.Sprintf("file%d.go", i)
		scope.paths[i] = name
		sourceTestWrite(t, r, name, fmt.Sprintf("package p\nfunc F%d() {}\n", i))
	}
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	for _, edited := range []bool{false, true} {
		if edited {
			for i, name := range scope.paths {
				sourceTestWrite(t, r, name, fmt.Sprintf("package p\nfunc F%d() { println(%d) }\n", i, i))
			}
		}
		g := scanGraph(t, r, "", scope)
		if len(g.nodes) != len(scope.paths) || g.skipped != 0 {
			t.Fatalf("edited=%t: %d nodes, %d skipped", edited, len(g.nodes), g.skipped)
		}
		for i, node := range g.nodes {
			if node.file.path != scope.paths[i] || node.name != fmt.Sprintf("F%d", i) || node.file.changed != edited {
				t.Fatalf("edited=%t: node %d = %s in %s", edited, i, node.name, node.file.path)
			}
		}
	}
}

func TestCodeGraphGitChanges(t *testing.T) {
	r := sourceTestRepository(t)
	const base = "package demo\nfunc One() int {\n return 1\n}\nfunc Two() {\n println(2)\n}\nfunc Three() {}\n"
	sourceTestWrite(t, r, "file name.go", base)
	sourceTestWrite(t, r, "gone.go", "package demo\nfunc Gone() {}\n")
	sourceTestGit(t, r, "add", "--all")
	sourceTestGit(t, r, "commit", "-m", "base")
	sourceTestGit(t, r, "mv", "file name.go", "current.go")
	sourceTestGit(t, r, "rm", "gone.go")
	staged := strings.Replace(base, "return 1", "return 8", 1)
	sourceTestWrite(t, r, "current.go", staged)
	sourceTestGit(t, r, "add", "current.go")
	sourceTestWrite(t, r, "current.go", strings.Replace(staged, " println(2)\n", "", 1))
	sourceTestWrite(t, r, "new.go", "package demo\nfunc Added() {}\n")
	sourceTestWrite(t, r, "binary.bin", "\x00\x01")
	g := scanGraph(t, r, "", graphScope{paths: []string{"binary.bin", "current.go", "gone.go", "new.go"}})
	seen := map[string]int{}
	for _, n := range g.nodes {
		seen[n.name]++
		if n.column != 0 || n.file.rows[n.focus].kind == sourceUnchanged {
			t.Fatalf("invalid change %+v", n)
		}
		if n.name == "One" {
			pair := n.file.rows[n.focus-1 : n.focus+1]
			if pair[0].text != " return 1" || pair[1].text != " return 8" || pair[0].kind != sourceDeleted || pair[1].kind != sourceAdded {
				t.Fatalf("missing staged patch %v", pair)
			}
		}
	}
	if seen["One"] != 1 || seen["Two"] != 1 || seen["Three"] != 0 || seen["Added"] != 1 || seen["gone.go"] != 1 || g.skipped != 1 || !g.partial {
		t.Fatalf("roots %v skipped %d", seen, g.skipped)
	}
}

func TestCodeGraphCommentEdits(t *testing.T) {
	for _, tt := range []struct {
		name, path, prefix, before, after, suffix, patch string
	}{
		{"PHPDoc", "service.php", "<?php\r\n/**\r\n", " * 以前\r\n", " * 更新说明\r\n", " */\r\nfunction run() {}\r\n", "@@ -3 +3 @@"},
		{"block body", "main.go", "package main\nfunc f() {\n/*\n", "old\n", "new\n", "*/\n}\n", "@@ -4 +4 @@"},
		{"deleted", "main.go", "package main\nfunc f() {\n", " // old\n", "", " work()\n}\n", "@@ -3 +2,0 @@"},
		{"added", "script.py", "def run():\n", "", "    # work()\n", "    work()\n", "@@ -1,0 +2 @@"},
		{"trailing", "main.ts", "function f() {\n", " run(); // old\n", " run(); // new\n", "}\n", "@@ -2 +2 @@"},
		{"remove trailing", "main.ts", "function f() {\n", " run(); // old\n", " run();\n", "}\n", "@@ -2 +2 @@"},
		{"inline", "main.ts", "function f() {\n", " run(/* old */ 1);\n", " run(/* new */ 1);\n", "}\n", "@@ -2 +2 @@"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := graphReview(&graphFile{path: tt.path}, tt.prefix+tt.after+tt.suffix, tt.prefix+tt.before+tt.suffix, tt.patch, true)
			// Some LSPs include the leading doc block in a method's range.
			d.client = &lsp.Client{Encoding: lsp.UTF16}
			d.declare(graphSymbol{Name: "run", Kind: 6, Range: lsp.Range{End: lsp.Position{Line: len(d.rowIndex)}}})
			b := graphScan{index: make(map[graphKey]int)}
			b.addEdits(d, 0)
			if len(b.queue) != 0 || len(b.delta.changes) != 1 || len(b.delta.nodes) != 1 || b.delta.nodes[0].name != tt.path {
				t.Fatalf("comment edits should be review-only: %+v, queue %v", b.delta, b.queue)
			}
			r := b.delta.changes[0]
			if r.end-r.start != strings.Count(tt.before+tt.after, "\n") {
				t.Fatalf("lost review rows: %+v", r)
			}
		})
	}
}

func TestCodeGraphMixedComments(t *testing.T) {
	const old = "<?php\nfunction run() {\n  // old\n  send('https://old'); // old\n  keep(); // old\n}\n"
	const current = "<?php\nfunction run() {\n  // new\n  send('https://new'); // new\n  keep(); // new\n}\n"
	d := graphReview(&graphFile{path: "service.php"}, current, old, "@@ -3,3 +3,3 @@", true)
	d.client = &lsp.Client{Encoding: lsp.UTF16}
	d.declare(graphSymbol{Name: "run", Kind: 12, Range: lsp.Range{End: lsp.Position{Line: 6}}})
	b := graphScan{index: make(map[graphKey]int)}
	b.addEdits(d, 0)
	if len(b.queue) != 1 || len(b.delta.nodes) != 1 || b.delta.nodes[0].anchor != d.rowIndex[3] {
		t.Fatalf("wanted one chain anchored on send: %+v", b.delta)
	}
	sites := d.callSites([]lsp.Range{
		{Start: lsp.Position{Line: 2, Character: 5}},
		{Start: lsp.Position{Line: 3, Character: 2}},
		{Start: lsp.Position{Line: 3, Character: 26}},
		{Start: lsp.Position{Line: 4, Character: 2}},
		{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 3}},
	}, true)
	if len(sites) != 1 || sites[0].Start != (lsp.Position{Line: 3, Character: 2}) {
		t.Fatalf("expected only the changed call, got %v", sites)
	}
}

func TestCodeGraphCommentOnlyTraversal(t *testing.T) {
	command, err := exec.LookPath("gopls")
	if err != nil {
		t.Skip("gopls unavailable")
	}
	r := sourceTestRepository(t)
	const base = "package demo\nfunc Daily() {\n // old\n Build() // old\n}\n"
	sourceTestWrite(t, r, "go.mod", "module example.com/comments\n\ngo 1.26.0\n")
	sourceTestWrite(t, r, "daily.go", base)
	sourceTestWrite(t, r, "other.go", "package demo\nfunc Caller() { Daily() }\nfunc Build() {}\n")
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	sourceTestWrite(t, r, "daily.go", strings.ReplaceAll(base, "old", "new"))
	g := scanGraph(t, r, "", graphScope{}, languageLaunch{server: extensions.LanguageServer{LanguageServer: peb.LanguageServer{
		Command: command, LanguageID: "go", Selectors: []peb.DocumentSelector{{Match: peb.FileSuffix, Pattern: ".go"}},
	}}})
	g.layout()
	if len(g.cards) != 1 || len(g.edges) != 0 || len(g.cards[0].lines) != 4 || g.partial {
		t.Fatalf("expected only the four review rows, got %v, links %v, partial %v", g.files, g.edges, g.partial)
	}
}

func TestCodeGraphChangedCallSites(t *testing.T) {
	command, err := exec.LookPath("gopls")
	if err != nil {
		t.Skip("gopls unavailable")
	}
	r := sourceTestRepository(t)
	sourceTestWrite(t, r, "go.mod", "module example.com/impact\n\ngo 1.26.0\n")
	const base = `package demo

func Daily(n int) {
	Before(n)
	Build(0)
	Build(n)
	After(n)
}
`
	sourceTestWrite(t, r, "daily.go", base)
	sourceTestWrite(t, r, "others.go", "package demo\nfunc Before(n int) {}\nfunc After(n int) {}\n")
	sourceTestWrite(t, r, "build.go", "package demo\nfunc Build(n int) {\n println(n)\n}\nfunc Unrelated() {}\n")
	sourceTestWrite(t, r, "caller.go", "package demo\nfunc Caller() {\n Before(1)\n Daily(2)\n After(3)\n}\n")
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	sourceTestWrite(t, r, "daily.go", strings.Replace(base, "Build(n)", "Build(n+1)", 1))
	launch := languageLaunch{server: extensions.LanguageServer{LanguageServer: peb.LanguageServer{
		Command: command, LanguageID: "go", Selectors: []peb.DocumentSelector{{Match: peb.FileSuffix, Pattern: ".go"}},
	}}}
	for _, scope := range []graphScope{{}, {fromFiles: true, paths: []string{"daily.go", "others.go"}}} {
		g := scanGraph(t, r, "", scope, launch)
		g.layout()
		if len(g.edges) != 2 || len(g.cards) != 3 || len(g.changes) != 1 {
			t.Fatalf("unexpected impact for %+v: files %v, links %+v", scope, g.files, g.edges)
		}
		for name, want := range map[string][]string{
			"daily.go":  {"func Daily(n int) {", "\tBuild(n)", "\tBuild(n+1)", "}"},
			"build.go":  {"func Build(n int) {", "}"},
			"caller.go": {"func Caller() {", " Daily(2)", "}"},
		} {
			var got []string
			c := &g.cards[g.files[name]]
			for _, line := range c.lines {
				if line.node >= 0 {
					got = append(got, c.file.rows[line.row].text)
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%s shows %q, want %q", name, got, want)
			}
		}
		for _, e := range g.edges {
			if g.nodes[e.from].name == "Daily" && e.row != 6 || g.nodes[e.to].name == "Daily" && e.y2 != g.cards[g.files["daily.go"]].lineY(6) {
				t.Fatalf("wrong change anchor %+v", e)
			}
		}
	}
}

func TestCodeGraphCallerChanges(t *testing.T) {
	command, err := exec.LookPath("gopls")
	if err != nil {
		t.Skip("gopls unavailable")
	}
	r := sourceTestRepository(t)
	sourceTestWrite(t, r, "go.mod", "module example.com/chain\n\ngo 1.26.0\n")
	write := func(value int) {
		sourceTestWrite(t, r, "root.go", fmt.Sprintf("package demo\nfunc Root(i int) int { return i + %d }\n", value))
		sourceTestWrite(t, r, "caller.go", fmt.Sprintf("package demo\nfunc Caller() int {\n n := %d\n println(n)\n return Root(n + %d)\n}\n", value, value))
	}
	write(1)
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	write(2)
	sourceTestGit(t, r, "commit", "-am", "update")
	hash := sourceTestGit(t, r, "rev-parse", "HEAD")
	write(3)
	sourceTestGit(t, r, "add", ".")
	write(4)
	launch := languageLaunch{server: extensions.LanguageServer{LanguageServer: peb.LanguageServer{
		Command: command, LanguageID: "go", Selectors: []peb.DocumentSelector{{Match: peb.FileSuffix, Pattern: ".go"}},
	}}}
	for _, tt := range []struct {
		group, revision, before, after string
		fromFiles                      bool
	}{
		{"", "", "2", "4", false},
		{"", "", "2", "4", true},
		{"staged", "", "2", "3", false},
		{"changes", "", "3", "4", false},
		{"history", hash, "1", "2", false},
	} {
		scope := graphScope{paths: []string{"root.go"}, group: tt.group, fromFiles: tt.fromFiles}
		g := scanGraph(t, r, tt.revision, scope, launch)
		g.layout()
		if len(g.cards) != 2 || len(g.edges) != 1 || len(g.changes) != 1 || len(g.columns[-1]) != 1 {
			t.Fatalf("%+v: unexpected graph %v, %d links, %d roots", tt, g.files, len(g.edges), len(g.changes))
		}
		c := &g.cards[g.columns[-1][0]]
		if !c.caller || !c.file.changed || c.file.path != "caller.go" || len(c.slots) != 5 || c.lines[c.slots[2].right].node >= 0 || c.file.rows[c.lines[c.slots[4].right].row].text != "}" {
			t.Fatalf("%+v: missing caller declaration, two edits or folded gap: %+v", tt, c.slots)
		}
		for i, prefix := range map[int]string{1: " n := ", 3: " return Root(n + "} {
			pair := c.slots[i]
			if pair.left < 0 || pair.right < 0 {
				t.Fatalf("%+v: missing side at %d", tt, i)
			}
			left, right := c.file.rows[c.lines[pair.left].row], c.file.rows[c.lines[pair.right].row]
			if !strings.HasPrefix(left.text, prefix+tt.before) || !strings.HasPrefix(right.text, prefix+tt.after) {
				t.Fatalf("%+v: wrong caller diff %q -> %q", tt, left.text, right.text)
			}
		}
		if e := g.edges[0]; e.row != c.lines[c.slots[3].right].row || e.y1 != c.lineY(e.row) {
			t.Fatalf("%+v: wrong call anchor %+v", tt, e)
		}
	}
}

func TestCodeGraphMultilineCallRanges(t *testing.T) {
	d := graphReview(&graphFile{}, "run(\n  newValue,\n)\n", "run(\n  oldValue,\n)\n", "@@ -2 +2 @@\n", true)
	sites := d.callSites([]lsp.Range{
		{Start: lsp.Position{}, End: lsp.Position{Line: 1}},
		{Start: lsp.Position{}, End: lsp.Position{Line: 2, Character: 1}},
		{Start: lsp.Position{Line: 2}, End: lsp.Position{Line: 3}},
	}, true)
	if len(sites) != 1 || sites[0].Start.Line != 1 {
		t.Fatalf("expected the call covering the edited argument only, got %v", sites)
	}
}

func TestCodeGraphGoplsTraversal(t *testing.T) {
	command, err := exec.LookPath("gopls")
	if err != nil {
		t.Skip("gopls unavailable")
	}
	r := sourceTestRepository(t)
	sourceTestWrite(t, r, "go.mod", "module example.com/graph\n\ngo 1.26.0\n")
	const base = `package example
func deep(n int) int {return n}
func leaf(n int) int {return deep(n)}
func helper(n int) int {return leaf(n)}
func Changed(n int) int {return helper(n)}
`
	sourceTestWrite(t, r, "library.go", base)
	sourceTestWrite(t, r, "use.go", `package example
func caller() int {
	x := Changed(1)
	return x + Changed(2)
}
func parent() int {return caller()}
func top() int {return parent()}
var third = parent
var alias = Changed
func unrelated(n int) int {return helper(n)}
`)
	sourceTestGit(t, r, "add", "--all")
	sourceTestGit(t, r, "commit", "-m", "base")
	sourceTestWrite(t, r, "library.go", strings.Replace(base, "return helper(n)", "return helper(n+1)", 1))
	launch := languageLaunch{server: extensions.LanguageServer{LanguageServer: peb.LanguageServer{
		Command: command, LanguageID: "go", Selectors: []peb.DocumentSelector{{Match: peb.FileSuffix, Pattern: ".go"}},
	}}}
	g := scanGraph(t, r, "", graphScope{}, launch)
	cols := map[string]int{"Changed": 0, "helper": 1, "caller": -1, "alias": -1}
	for _, n := range g.nodes {
		if col, ok := cols[n.name]; !ok || n.column != col {
			t.Fatalf("unexpected %q in column %d", n.name, n.column)
		}
		delete(cols, n.name)
	}
	if len(cols) != 0 || len(g.edges) != 4 || len(g.cards) != 2 {
		t.Fatalf("missing symbols %v, got %d cards and %d edges, partial %t", cols, len(g.cards), len(g.edges), g.partial)
	}
	g.layout()
	sites := make(map[int]int)
	for _, edge := range g.edges {
		from, to := g.nodes[edge.from], g.nodes[edge.to]
		want := graphUp
		switch from.name {
		case "alias":
			want = 0
		case "Changed":
			want = graphDown
		}
		if edge.direction != want {
			t.Fatalf("%s -> %s has direction %d, want %d", from.name, to.name, edge.direction, want)
		}
		start, end := from, to
		if edge.reverse {
			start, end = to, from
		}
		if start.depth != 0 || end.depth != 1 || edge.reverse != (want != graphDown) {
			t.Fatalf("expected an arrow away from Changed, got %s (%d) -> %s (%d)", start.name, start.depth, end.name, end.depth)
		}
		if from.name == "caller" && to.name == "Changed" {
			sites[edge.row] = edge.y1
			if edge.direction != graphUp || edge.y2 != g.cards[to.card].lineY(to.anchor) {
				t.Fatalf("invalid call anchor %+v", edge)
			}
		}
	}
	if len(sites) != 2 || sites[3]-sites[2] != graphLineHeight {
		t.Fatalf("repeated calls must leave from distinct lines: %v", sites)
	}
	full := scanGraph(t, r, "", graphScope{full: true}, launch)
	// Further hops can stay on the same card as the first.
	deeper := map[string]uint32{"parent": 2, "leaf": 2, "top": 3, "third": 3, "deep": 3}
	for _, n := range full.nodes {
		if depth, ok := deeper[n.name]; ok && n.depth == depth {
			delete(deeper, n.name)
		}
	}
	if len(deeper) != 0 {
		t.Fatalf("full call chain missing symbols at expected depths: %v", deeper)
	}
}

func TestCodeGraphFileTraversal(t *testing.T) {
	command, err := exec.LookPath("gopls")
	if err != nil {
		t.Skip("gopls unavailable")
	}
	r := sourceTestRepository(t)
	sourceTestWrite(t, r, "go.mod", "module example.com/file\n\ngo 1.26.0\n")
	long := "\treturn len(\"" + strings.Repeat("中文", 40) + "\") + Second()"
	sourceTestWrite(t, r, "center.go", "package example\nfunc A() int { return First() }\nfunc B() int {\n"+long+"\n}\n")
	sourceTestWrite(t, r, "calls.go", "package example\nfunc RunA() int { return A() }\nfunc RunB() int { return B() }\n")
	sourceTestWrite(t, r, "targets.go", "package example\nfunc First() int { return 1 }\nfunc Second() int { return 2 }\n")
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	g := scanGraph(t, r, "", graphScope{paths: []string{"center.go"}, fromFiles: true}, languageLaunch{server: extensions.LanguageServer{LanguageServer: peb.LanguageServer{
		Command: command, LanguageID: "go", Selectors: []peb.DocumentSelector{{Match: peb.FileSuffix, Pattern: ".go"}},
	}}})
	g.scale = 1
	g.layout()
	if len(g.cards) != 3 || len(g.changes) != 0 || len(g.edges) != 4 {
		t.Fatalf("expected callers and callees for both declarations, got %+v, edges %+v", g.nodes, g.edges)
	}
	c := &g.cards[g.files["center.go"]]
	var text strings.Builder
	for _, line := range c.lines {
		if line.row == 3 {
			part := long[line.start:line.end]
			if sourceCodeColumns(part) > graphCodeColumns {
				t.Fatal("wrapped line exceeds the card width")
			}
			text.WriteString(part)
		}
	}
	if text.String() != long {
		t.Fatalf("lost code on wrapped line %q", text.String())
	}
	for _, edge := range g.edges {
		if g.nodes[edge.to].name == "Second" {
			id, row := g.hit(20, float32(edge.y1))
			if id != edge.from || row != 3 || edge.y1 <= c.lineY(3) || edge.offset != strings.Index(long, "Second") {
				t.Fatalf("call not anchored to its continuation: %+v, hit %d row %d", edge, id, row)
			}
			return
		}
	}
	t.Fatal("missing outgoing call on wrapped line")
}

func TestCodeGraphPlainFileWithoutGit(t *testing.T) {
	r := sourceRepository{Backend: newPencodeBackend(t)}
	workspace, err := r.Backend.OpenWorkspace(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r.Root = workspace.Path
	const name = "notes.txt"
	text := strings.Repeat("no symbols\n", 12) + strings.Repeat("x", graphDiffColumns*2+1)
	sourceTestWrite(t, r, name, text)
	g := scanGraph(t, r, "", graphScope{paths: []string{name}, fromFiles: true})
	if len(g.cards) != 0 {
		t.Fatal("plain text without edits or symbols should not show the entire file")
	}
	f := &graphFile{path: name}
	graphReview(f, text, "", "", true)
	g.merge(graphDelta{nodes: []graphNode{{file: f, focus: 12, anchor: 12}}, changes: []graphRegion{{12, 13, 12, 0}}})
	g.layout()
	if len(g.cards[0].lines) != 3 {
		t.Fatal("only the edited long line should be wrapped")
	}
	var view sourceVNodeView
	g.width, g.height, g.scale = 640, 400, .25
	m := &workspaceModel{backend: r.Backend}
	defer m.closeHighlightWorker()
	view.reset()
	g.renderPlane(m, &view)
	if len(g.cards[0].numbers) != 1 {
		t.Fatal("each logical line needs exactly one line number at minimum zoom")
	}
}

func TestCodeGraphFileMenu(t *testing.T) {
	const name = "resources/main.go"
	const draft = "package demo\n\nfunc Saved() {}\n\n// unsaved\nfunc Draft() {}\n// end\n"
	r := sourceTestRepository(t)
	sourceTestWrite(t, r, name, "package demo\n\nfunc Saved() {}\n")
	sourceTestWrite(t, r, "other.go", "package demo\nfunc Other() {}\n")
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	sourceTestWrite(t, r, "other.go", "package demo\nfunc Another() {}\n")
	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", name)
	app, m, _, state := languageInteractionFixture(t)
	sourceWait(t, app, m)
	m.languages.servers = nil
	p := m.activeProjectState()
	if !m.updateActiveContent(draft) {
		t.Fatal("could not edit file")
	}
	fileContextRightClick(t, app, m, state, m.projectTreeRowID(p, name))
	editorContextClick(t, app, m, state, "file-context-code-graph")
	tab := m.sourceState().activeTab()
	if tab == nil || tab.graph == nil || !tab.graph.scope.fromFiles || !tab.graph.scope.contains(name) || tab.Preview || tab.Root != r.Root {
		t.Fatal("expected pinned file graph")
	}
	g := tab.graph
	deadline := time.Now().Add(10 * time.Second)
	for g.output != nil && time.Now().Before(deadline) {
		languageInteractionStep(t, app)
		time.Sleep(time.Millisecond)
	}
	g.layout()
	if g.output != nil || len(g.cards) != 1 || len(g.changes) == 0 || len(g.cards[0].lines) != 4 || g.cards[0].file.current != draft {
		t.Fatalf("file graph must show only the draft changes, got %d nodes, %d cards, %q", len(g.nodes), len(g.cards), g.message)
	}
	m.selectProjectTab(p, name)
	m.sourceChanged()
	languageInteractionStep(t, app)
	tabContextRightClick(t, app, m, state, "active-tab")
	editorContextClick(t, app, m, state, "tab-context-code-graph")
	if s := m.sourceState(); s.activeTab() != tab || len(s.Tabs) != 1 || !m.files[name].Dirty {
		t.Fatal("tab menu did not reuse the graph or changed the draft")
	}
	p.tree.selection.set(name)
	p.tree.selection.toggle("other.go")
	p.tree.selection.toggle("resources")
	fileContextRightClick(t, app, m, state, m.projectTreeRowID(p, name))
	editorContextClick(t, app, m, state, "file-context-code-graph")
	multi := m.sourceState().activeTab()
	if multi == nil || multi == tab || multi.graph == nil || !slices.Equal(multi.graph.scope.paths, []string{"other.go", name}) {
		t.Fatal("expected a separate graph for the selected files, excluding folders")
	}
	g = multi.graph
	deadline = time.Now().Add(10 * time.Second)
	for g.output != nil && time.Now().Before(deadline) {
		languageInteractionStep(t, app)
		time.Sleep(time.Millisecond)
	}
	if g.output != nil || len(g.cards) != 2 || len(g.columns[0]) != 2 || g.cards[g.files[name]].file.current != draft || len(g.changes) == 0 {
		t.Fatalf("wrong selected file graph %v", g.files)
	}
}

func TestCodeGraphDocumentSymbolOwnership(t *testing.T) {
	var items []graphDocumentSymbol
	if err := json.Unmarshal([]byte(`[{"name":"Box","kind":5,"range":{"start":{"line":0},"end":{"line":6}},"children":[{"name":"compute","kind":6,"selectionRange":{"start":{"line":1,"character":3}},"range":{"start":{"line":1},"end":{"line":5}},"children":[{"name":"local","kind":13,"range":{"start":{"line":3},"end":{"line":4}}}]}]}]`), &items); err != nil {
		t.Fatal(err)
	}
	d := graphDocument{file: &graphFile{path: "code.ts"}, owners: make([]int, 7)}
	d.declarations(items)
	if s := d.owner(3); s.Name != "compute" || s.parent != 1 || s.SelectionRange.Start.Character != 3 || d.owner(5).Name != "Box" || d.owner(6).Name != "" {
		t.Fatalf("unexpected owner %+v", s)
	}
	d.client = &lsp.Client{}
	b := graphScan{sourceRepository: sourceRepository{Root: t.TempDir()}, index: make(map[graphKey]int)}
	for range 10 {
		b.node(&d, d.owner(3), 3, 0, graphBoth, 0)
	}
	if len(b.queue) != 1 || len(b.targets) != 1 {
		t.Fatal("cycle scheduled more than once")
	}
	if b.document(lsp.FileURI(filepath.Join(t.TempDir(), "outside.go"))) != nil {
		t.Fatal("read reference outside repository")
	}
}

func TestCodeGraphPHPMethodBlocks(t *testing.T) {
	r := sourceTestRepository(t)
	name := "notice/app/logic/build/" + strings.Repeat("module/", 8) + "Plan.php"
	const old = `<?php
class Plan {
    private static function autoPlans(int $level): iterable
    {
        $text = "} function fake() {";
        // } class Hidden {
        if ($level) {
            yield 1;
        }
        yield 2;
    }
    public function collect() {
        return 3;
    }
}
`
	sourceTestWrite(t, r, name, old)
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	sourceTestWrite(t, r, name, strings.NewReplacer("1;", "4;", "2;", "5;", "3;", "6;").Replace(old))
	g := scanGraph(t, r, "", graphScope{})
	g.width, g.height, g.scale = graphCardWidth, 500, 1
	g.layout()
	if len(g.changes) != 2 || len(g.cards) != 1 {
		t.Fatalf("expected two methods on one card, got %+v", g.nodes)
	}
	c := &g.cards[0]
	var visible []int
	for i, pair := range c.slots {
		line := c.lines[pair.right]
		if line.node < 0 {
			visible = append(visible, 0)
			continue
		}
		row := c.file.rows[line.row]
		visible = append(visible, row.number)
		if row.kind == sourceAdded {
			id, focus := g.hit(graphCardWidth-10, float32(graphHeader+i*graphLineHeight+10))
			if id != line.node || focus != line.row || c.lineY(focus) != c.lineY(focus-1) {
				t.Fatalf("line %d selected node %d, row %d, slots %+v", row.number, id, focus, c.slots)
			}
		}
	}
	if !slices.Equal(visible, []int{2, 3, 4, 0, 8, 0, 10, 11, 12, 13, 14, 15}) {
		t.Fatalf("unexpected source lines, 0 marks a fold: %v", visible)
	}
	m := &workspaceModel{backend: r.Backend}
	defer m.closeHighlightWorker()
	var view sourceVNodeView
	view.reset()
	g.renderPlane(m, &view)
	text := hoverNodeText(view.nodes())
	if strings.Count(text, "private static function autoPlans(int $level): iterable") != 1 ||
		strings.Count(text, "public function collect() {") != 1 || strings.Count(text, "...") != 2 ||
		strings.Contains(text, "Plan::") || strings.Contains(text, "fake") {
		t.Fatalf("missing PHP method context in %q", text)
	}
}

func TestCodeGraphRenamedMethodBlock(t *testing.T) {
	const old = `<?php
class Plans
{
    private static function autoPlan(
        int $level
    ): iterable
    {
        prepare();
        yield 1;
        finish();
    }
}
`
	current := strings.NewReplacer("autoPlan(", "autoPlans(", "yield 1", "yield 2").Replace(old)
	d := graphReview(&graphFile{path: "Plans.php"}, current, old, "@@ -4 +4 @@\n@@ -9 +9 @@", true)
	// LSP supplies declaration extents but not the lines of the opening braces.
	symbol := func(name string, kind graphSymbolKind, first, end int) graphDocumentSymbol {
		at := lsp.Position{Line: first}
		return graphDocumentSymbol{graphSymbol: graphSymbol{Name: name, Kind: kind,
			Range: lsp.Range{Start: at, End: lsp.Position{Line: end}}, SelectionRange: lsp.Range{Start: at}}}
	}
	class := symbol("Plans", 5, 1, 12)
	class.Children = []graphDocumentSymbol{symbol("autoPlans", 6, 3, 11)}
	d.declarations([]graphDocumentSymbol{class})
	b := graphScan{index: make(map[graphKey]int)}
	b.addEdits(d, 0)
	var g codeGraph
	g.merge(b.delta)
	g.layout()
	c := &g.cards[0]
	var got []string
	for _, pair := range c.slots {
		line := c.lines[pair.right]
		switch {
		case line.node < 0:
			got = append(got, "...")
		case pair.left != pair.right:
			got = append(got, c.file.rows[c.lines[pair.left].row].text, c.file.rows[line.row].text)
		default:
			got = append(got, c.file.rows[line.row].text)
		}
	}
	want := []string{"class Plans", "{", "    private static function autoPlan(", "    private static function autoPlans(",
		"        int $level", "    ): iterable", "    {", "...", "        yield 1;", "        yield 2;", "...", "    }", "}"}
	if len(g.changes) != 1 || !slices.Equal(got, want) {
		t.Fatalf("expected one method with a paired rename and edit, got %q", got)
	}
}

func TestCodeGraphAdjacentMethods(t *testing.T) {
	const old = "package demo\nfunc (b *Box[K, V]) Run() { f() }\nfunc (c Cache) Run() { f() }\n"
	d := graphReview(&graphFile{path: "main.go"}, strings.ReplaceAll(old, "f()", "g()"), old, "@@ -2,2 +2,2 @@", true)
	d.goDeclarations()
	b := graphScan{index: make(map[graphKey]int)}
	b.addEdits(d, 0)
	g := codeGraph{scale: 1}
	g.merge(b.delta)
	g.layout()
	c := &g.cards[0]
	if len(c.slots) != 2 || len(g.nodes) != 2 {
		t.Fatalf("one-line methods should appear exactly once: %+v, %+v", g.nodes, c.slots)
	}
	for i := range 2 {
		if c.lineY(1+i) != c.lineY(3+i) {
			t.Fatalf("method %d lost its paired row: %+v", i, c.slots)
		}
		for side := range 2 {
			id, row := g.hit(float32(20+side*graphCardWidth/2), float32(c.lineY(1+i)))
			if id != i || row != 1+i+2*side {
				t.Fatalf("method %d, side %d hit node %d row %d", i, side, id, row)
			}
		}
	}
}

func TestCodeGraphRelatedMethods(t *testing.T) {
	const old = "package demo\nfunc A() {\n f()\n}\nfunc B() {\n f()\n}\n"
	d := graphReview(&graphFile{path: "caller.go"}, strings.ReplaceAll(old, "f()", "g()"), old, "@@ -3 +3 @@\n@@ -6 +6 @@", true)
	d.goDeclarations()
	d.client = &lsp.Client{Encoding: lsp.UTF16}
	b := graphScan{scope: graphScope{full: true}, index: make(map[graphKey]int)}
	b.node(d, d.owner(5), d.rowIndex[5], -1, graphUp, 1)
	g := codeGraph{scale: 1}
	g.merge(b.delta)
	g.layout()
	if len(g.changes) != 0 || len(b.queue) != 1 || len(g.cards) != 1 {
		t.Fatalf("related edits seeded extra changes or traversals: %+v, %+v", g.changes, b.queue)
	}
	c := &g.cards[0]
	for line, want := range map[int]string{2: "A", 5: "B"} {
		id, row := g.hit(-graphPitchX+graphCardWidth-5, float32(c.lineY(d.rowIndex[line])))
		if id < 0 || g.nodes[id].name != want || row != d.rowIndex[line] {
			t.Fatalf("caller edit in %s points at node %d row %d", want, id, row)
		}
	}
}

func TestCodeGraphTabAndViewport(t *testing.T) {
	r := sourceTestRepository(t)
	sourceTestWrite(t, r, "resources/main.go", "package demo\n")
	sourceTestGit(t, r, "add", "--all")
	sourceTestGit(t, r, "commit", "-m", "base")
	var code strings.Builder
	code.WriteString("package demo\n")
	for i := range 160 {
		fmt.Fprintf(&code, "func Row%d() {}\n", i)
	}
	sourceTestWrite(t, r, "resources/main.go", code.String())
	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", "resources/main.go")
	app, m, _, state := languageInteractionFixture(t)
	s := m.sourceState()
	sourceWait(t, app, m)
	m.languages.servers = nil
	click := func(ref string) { t.Helper(); editorContextClick(t, app, m, state, ref) }
	checkGraph := func(active bool) {
		t.Helper()
		checkActivityButton(t, m, "code-graph", "aria-pressed", "icons/code-graph.svg", active)
	}
	checkGraph(false)
	click("code-graph")
	tab := s.activeTab()
	if tab == nil || tab.graph == nil || tab.textDiff() || tab.Preview || m.languageDiffTab() != nil {
		t.Fatal("expected pinned graph tab")
	}
	g := tab.graph
	settle := func() {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for g.output != nil && time.Now().Before(deadline) {
			languageInteractionStep(t, app)
			time.Sleep(time.Millisecond)
		}
		languageInteractionStep(t, app)
		if g.output != nil || g.message != "" {
			t.Fatalf("graph not ready %q", g.message)
		}
	}
	settle()
	checkGraph(true)
	if len(g.nodes) != 160 || len(g.cards) != 1 || len(g.changes) != 160 || len(s.Tabs) != 1 {
		t.Fatalf("got %d nodes, %d tabs", len(g.nodes), len(s.Tabs))
	}
	if _, ok := m.fontResources.HTMLNode(m.surface, "cg-node-0"); !ok || len(g.cards[0].numbers) >= 100 {
		t.Fatal("expected one virtualized file card")
	}
	click("cg-previous")
	languageInteractionStep(t, app)
	if g.selected != 159 || g.cards[0].numbers[g.nodes[159].focus] == "" {
		t.Fatalf("previous change %d is not visible", g.selected)
	}
	click("cg-next")
	if g.selected != 0 {
		t.Fatal("next change did not wrap")
	}
	click("cg-close")
	languageInteractionStep(t, app)
	rect := editorContextBounds(t, m, "cg-canvas")
	x, y := float64(rect.X+g.x+80), float64(rect.Y+g.y+float32(g.cards[0].lineY(g.nodes[0].focus))*g.scale)
	state.Enqueue(input.Event{Kind: input.EventMouseMove, X: x, Y: y})
	state.Enqueue(input.Event{Kind: input.EventMouseWheel, WheelY: 1})
	oldScale, oldX := g.scale, g.x
	languageInteractionStep(t, app)
	if g.scale <= oldScale || math.Abs(float64((float32(x)-rect.X-g.x)/g.scale-(float32(x)-rect.X-oldX)/oldScale)) > .01 {
		t.Fatal("zoom lost pointer anchor")
	}
	g.zoom(2, float32(x)-rect.X, float32(y)-rect.Y)
	m.refreshRegion(m.fontResources, pencodeRefreshCodeGraph)
	languageInteractionStep(t, app)
	if width := editorContextBounds(t, m, "cg-node-0").Width; width != graphCardWidth*g.scale {
		t.Fatalf("zoomed card width %v does not match layout width %v", width, graphCardWidth*g.scale)
	}
	found := false
	for entity, text := range m.fontResources.Query[scene.Text2D]() {
		if visibility, _ := m.fontResources.Get[scene.Visibility](entity); !visibility.Visible || text.Ref().Value.Len() > 24 || !strings.Contains(text.Ref().Value.String(), "Row0") {
			continue
		}
		transform := m.fontResources.Ref[scene.UIGlobalTransform](entity)
		if math.Abs(float64(transform.Matrix[13])-y) > 24 {
			continue
		}
		if text.Ref().FontSize != 26 || transform.Matrix[0] != 1 || transform.Matrix[5] != 1 {
			t.Fatalf("zoom must rasterize native 26px text, got %g with scale %g", text.Ref().FontSize, transform.Matrix[0])
		}
		found = true
	}
	if !found {
		t.Fatal("no zoomed code text rendered")
	}
	state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
	state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x, Y: y})
	languageInteractionStep(t, app)
	if g.selected != 0 {
		t.Fatalf("selected %d", g.selected)
	}
	var v sourceVNodeView
	if n := testing.AllocsPerRun(50, func() {
		v.reset()
		g.renderPlane(m, &v)
		v.nodes()
	}); n != 0 {
		t.Fatalf("warm graph plane allocated %v times", n)
	}
	languageInteractionStep(t, app)
	if _, ok := m.fontResources.HTMLNode(m.surface, "cg-detail"); ok || editorContextBounds(t, m, "cg-canvas").Height != rect.Height {
		t.Fatal("selecting a node changed the graph viewport")
	}
	click("cg-open")
	languageInteractionStep(t, app)
	if s.visible() || m.activePath != "resources/main.go" {
		t.Fatal("node did not navigate to its file")
	}
	click("sc-tab:code-graph")
	click("cg-close")
	state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
	languageInteractionStep(t, app)
	state.Enqueue(input.Event{Kind: input.EventMouseMove, X: x + 45, Y: y - 300})
	state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x + 45, Y: y - 300})
	languageInteractionStep(t, app)
	if g.y >= 0 || g.selected != -1 {
		t.Fatalf("pan y %v, selected %d", g.y, g.selected)
	}
	pan := g.y
	m.selectTab("resources/main.go")
	m.sourceChanged()
	languageInteractionStep(t, app)
	checkGraph(false)
	click("code-graph")
	if s.activeTab() != tab || g.y != pan {
		t.Fatal("view not preserved")
	}
	m.activeProjectState().sidebarCollapsed = true
	m.sourceChanged()
	languageInteractionStep(t, app)
	checkGraph(true)
	click("code-graph")
	if s.activeTab() != tab || len(s.Tabs) != 1 {
		t.Fatal("graph duplicated")
	}
	sourceTestWrite(t, r, "resources/main.go", "package demo\n")
	click("cg-refresh")
	settle()
	if len(g.nodes) != 0 {
		t.Fatalf("stale nodes after refresh %d", len(g.nodes))
	}
	click("sc-close-tab:code-graph")
	if s.visible() || len(s.Tabs) != 0 || m.activePath != "resources/main.go" {
		t.Fatal("closing graph did not restore editor")
	}
}

func TestCodeGraphSplitRows(t *testing.T) {
	long := strings.Repeat("x", graphDiffColumns+1)
	short := strings.Repeat("y", 64)
	file := &graphFile{path: "diff.txt"}
	graphReview(file, short+"\n"+long+"\nkeep\nextra\n", long+"\n"+short+"\ngone\nkeep\n", "@@ -1,3 +1,2 @@\n@@ -4,0 +4 @@\n", true)
	g := codeGraph{scale: 1, selected: -1}
	g.merge(graphDelta{nodes: []graphNode{{file: file, focus: 3, anchor: 3}}, changes: []graphRegion{{0, 5, 0, 0}, {6, 7, 6, 0}}})
	g.layout()
	c := &g.cards[0]
	if len(c.slots) != 7 || c.lineY(0) != c.lineY(3) || c.lineY(1) != c.lineY(4) || c.lineY(2) != c.lineY(4)+2*graphLineHeight {
		t.Fatalf("misaligned replacement rows: %+v", c.slots)
	}
	for i, want := range [][2]int{{0, 3}, {0, -1}, {1, 4}, {-1, 4}, {2, -1}, {5, 5}, {-1, 6}} {
		pair := c.slots[i]
		for side, index := range [2]int{pair.left, pair.right} {
			if want[side] < 0 {
				if index >= 0 {
					t.Fatalf("expected blank side %d at %d", side, i)
				}
				continue
			}
			if index < 0 || c.lines[index].row != want[side] {
				t.Fatalf("slot %d side %d points to wrong line: %+v", i, side, pair)
			}
			if i != 5 {
				y := graphHeader + i*graphLineHeight + graphLineHeight/2
				if _, row := g.hit(float32(side*graphCardWidth/2+20), float32(y)); row != want[side] {
					t.Fatalf("slot %d side %d hit row %d", i, side, row)
				}
			}
		}
	}
	if file.rows[1].currentLine != 1 || file.rows[2].currentLine != 2 {
		t.Fatal("old lines must navigate to their replacement or the next surviving line")
	}
	if c.anchorY(4, graphDiffColumns) != c.lineY(4)+graphLineHeight {
		t.Fatal("continuation anchor missed its visual row")
	}
}

func TestCodeGraphSyntaxHighlight(t *testing.T) {
	const prefix = "package demo\r\nfunc Total() int {\r\n"
	const added = "\treturn 42 // 这段中文注释会超出节点宽度，应该自动换行并且完整保留高亮"
	file := &graphFile{path: "demo.go"}
	graphReview(file, prefix+added+"\r\n}\r\n", prefix+"\treturn 7\r\n}\r\n", "@@ -3 +3 @@\n", true)
	g := &codeGraph{width: 600, height: 400, scale: 1}
	g.merge(graphDelta{nodes: []graphNode{{name: "Total", file: file, anchor: 3, focus: 3}}, changes: []graphRegion{{2, 4, 2, 0}}})
	g.selectNode(0)
	tab := &sourceTab{Key: "code-graph", graph: g}
	m := &workspaceModel{backend: newPencodeBackend(t)}
	m.sourceControl.Tabs, m.sourceControl.Active = []*sourceTab{tab}, tab.Key
	defer m.closeHighlightWorker()
	var view sourceVNodeView
	render := func() {
		view.reset()
		g.render(m, &view)
		view.nodes()
	}
	var previous string
	for _, theme := range []string{"monokai", "light-plus"} {
		m.syntaxTheme, _ = syntax.BuiltinTheme(theme)
		revision := m.highlightRevision
		deadline := time.Now().Add(10 * time.Second)
		for {
			m.pollHighlight()
			render()
			if g.pending == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("graph highlighting did not finish")
			}
			time.Sleep(time.Millisecond)
		}
		if m.highlightRevision != revision+2 || len(g.highlights) != 2 {
			t.Fatal("expected one parse per visible file version")
		}
		nodes := view.nodes()
		canvas := nodes[1].Children
		keyword := hoverTokenStyle(canvas, "return")
		if keyword == "" || keyword == previous {
			t.Fatalf("incorrect %s keyword style %q", theme, keyword)
		}
		previous = keyword
		for _, literal := range []string{"7", "42"} {
			color := hoverTokenStyle(canvas, literal)
			if color == "" || color == keyword {
				t.Fatalf("incorrect %s style for %q: %q", theme, literal, color)
			}
		}
		if !strings.Contains(hoverNodeText(canvas), added) {
			t.Fatal("highlighting lost part of a wrapped line")
		}
	}
	if n := testing.AllocsPerRun(50, func() {
		view.reset()
		g.renderPlane(m, &view)
		view.nodes()
	}); n != 0 {
		t.Fatalf("warm highlighted plane allocated %g times", n)
	}
	g.selectNode(-1)
	g.x = -graphPitchX
	render()
	if len(g.highlights) != 0 {
		t.Fatal("offscreen file retained its syntax paint")
	}
}

func TestCodeGraphFileRegions(t *testing.T) {
	file := &graphFile{path: "src/verify.php", rows: make([]graphLine, 100)}
	other := &graphFile{path: "test/verify.php", rows: make([]graphLine, 10)}
	g := codeGraph{scale: 1.44, x: 100, y: 40, selected: -1}
	g.merge(graphDelta{nodes: []graphNode{
		{file: file, name: "Changed", focus: 4, anchor: 1},
		{file: other, name: "Target", focus: 3, anchor: 3, column: 1},
	}, sites: []graphSite{{from: 0, to: 1, row: 4, direction: graphDown}}})
	g.layout()
	oldY := g.edges[0].y1
	// More sites in the first file can arrive on a later worker batch.
	g.merge(graphDelta{nodes: []graphNode{
		{file: file, name: "Caller", focus: 69, anchor: 68, column: -1},
	}, sites: []graphSite{
		{from: 0, to: 1, row: 4},
		{from: 2, to: 0, row: 69, direction: graphUp},
		{from: 2, to: 1, row: 95},
	}})
	g.layout()
	if len(g.cards) != 2 || len(g.columns[0]) != 1 || len(g.columns[-1]) != 0 || len(g.edges) != 3 {
		t.Fatalf("cards=%d columns=%v edges=%d", len(g.cards), g.columns, len(g.edges))
	}
	c := &g.cards[0]
	if len(c.lines) > 24 || g.edges[0].y1 != oldY || g.edges[0].direction != graphDown || g.edges[1].y2 != c.lineY(1) {
		t.Fatal("overlapping regions, folded gaps or declaration anchor incorrect")
	}
	for i, row := range []int{4, 69, 95} {
		edge := g.edges[i]
		id, hit := g.hit(g.x+20, g.y+float32(edge.y1)*g.scale)
		if id != edge.from || hit != row || edge.y1 != c.lineY(row) {
			t.Fatalf("edge %d hit symbol %d row %d, want %d at %d", i, id, hit, edge.from, row)
		}
	}
}

func TestCodeGraphReviewArrows(t *testing.T) {
	file := &graphFile{path: "changed.go", changed: true, rows: make([]graphLine, 8)}
	caller := &graphFile{path: "caller.go", rows: make([]graphLine, 4)}
	var g codeGraph
	g.merge(graphDelta{
		nodes: []graphNode{
			{file: file, focus: 1, anchor: 1},
			{file: file, focus: 6, anchor: 6},
			{file: caller, focus: 2, anchor: 0, column: -1, depth: 1},
			{file: file, focus: 7, anchor: 7, column: 1, depth: 1},
		},
		changes: []graphRegion{{1, 2, 1, 0}, {6, 7, 6, 1}},
		sites: []graphSite{
			{from: 2, to: 0, row: 2, direction: graphUp},
			{from: 2, to: 0, row: 3},
			{from: 0, to: 1, row: 1, direction: graphDown},
			{from: 0, to: 1, row: 1, direction: graphUp},
			{from: 1, to: 3, row: 6, direction: graphDown},
		},
	})
	g.layout()
	changed, other := &g.cards[0], &g.cards[1]
	want := [][2]string{
		{graphEndpointStyle(0, changed.lineY(1)), graphEndpointStyle(-graphGap, other.lineY(2))},
		{graphEndpointStyle(0, changed.lineY(1)), graphEndpointStyle(-graphGap, other.lineY(3))},
		{graphEndpointStyle(graphCardWidth, changed.lineY(6)), graphEndpointStyle(graphCardWidth, changed.lineY(1))},
		{graphEndpointStyle(graphCardWidth, changed.lineY(6)), graphEndpointStyle(graphCardWidth, changed.lineY(7))},
	}
	if len(g.edges) != len(want) {
		t.Fatalf("got %d edges, want %d", len(g.edges), len(want))
	}
	var view sourceVNodeView
	for i := range g.edges {
		e := &g.edges[i]
		for _, selected := range []int{-1, e.from, e.to} {
			view.reset()
			e.render(&view, i, g.cards[g.nodes[e.from].card].column, g.cards[g.nodes[e.to].card].column, selected, nil)
			view.nodes()
			if e.source != want[i][0] || e.target != want[i][1] {
				t.Fatalf("edge %d selected %d: got %s -> %s, want %v", i, selected, e.source, e.target, want[i])
			}
		}
	}
}

func TestCodeGraphCurves(t *testing.T) {
	var view sourceVNodeView
	for _, tt := range []struct {
		classes          string
		from, to, y1, y2 int
	}{
		{"cg-curve", 0, 1, 70, 110},
		{"cg-curve", 0, 1, 110, 70},
		{"cg-curve", 1, 0, 70, 110},
		{"cg-curve", 0, 0, 70, 70},
		{"cg-curve|cg-vertical|cg-curve", 0, 0, 900, 70},
		{"cg-curve", 0, 1, 70, 70},
	} {
		e := graphEdge{y1: tt.y1, y2: tt.y2}
		view.reset()
		e.render(&view, 0, tt.from, tt.to, -1, nil)
		parts := view.nodes()[0].Children
		var classes []string
		for _, part := range parts {
			for _, attr := range part.Attributes {
				if attr.Name == "class" {
					classes = append(classes, attr.Value)
				}
			}
		}
		if got := strings.Join(classes, "|"); got != tt.classes+"|cg-endpoint|cg-endpoint" {
			t.Fatalf("route %+v: got %q", tt, got)
		}
		source, target := parts[len(parts)-2], parts[len(parts)-1]
		x1, x2, y1, y2 := graphCardWidth, graphPitchX, tt.y1, tt.y2
		if tt.from >= tt.to {
			x2 = graphCardWidth
			if tt.from > tt.to {
				x1 = graphPitchX
			} else if y1 == y2 {
				y1, y2 = y1-6, y2+6
			}
		}
		if len(source.Children) != 0 || len(target.Children) != 0 ||
			source.Attributes[1].Value != graphEndpointStyle(x1, y1) || target.Attributes[1].Value != graphEndpointStyle(x2, y2) {
			t.Fatalf("misplaced endpoints for %+v: %s, %s", tt, e.source, e.target)
		}
	}
}

func TestCodeGraphArrowShaft(t *testing.T) {
	for _, tt := range []struct {
		from, to, rise int
	}{
		{0, 0, 0}, {0, 0, 80}, {0, 0, -80}, {0, 0, -900},
		{0, 1, 40}, {1, 0, -40}, {1, 0, 0}, {0, 1, 900}, {2, 0, -900},
	} {
		edge := graphEdge{y1: 1000, y2: 1000 + tt.rise}
		edge.route(tt.from, tt.to, "123456")
		src := edge.curveSrc
		if edge.endSrc != "" {
			asset, _, _ := strings.Cut(src, "?")
			if strings.Contains(string(graphCurveSVG(asset)), "translate(") {
				t.Fatalf("arrow on source bend for %+v", tt)
			}
			src = edge.endSrc
		}
		asset, _, _ := strings.Cut(src, "?")
		svg := string(graphCurveSVG(asset))
		// The last control point, the curve end and the shaft must share
		// a baseline, with no new path or move before the horizontal run.
		path, _, _ := strings.Cut(svg, "/>")
		i := strings.LastIndex(path, " C")
		if i < 0 {
			t.Fatalf("missing curve for %+v: %s", tt, svg)
		}
		var cx, cy, lastX, lastY, tail, y, tip int
		if _, err := fmt.Sscanf(path[i:], " C%d %d %d %d %d %d H%d", &cx, &cy, &lastX, &lastY, &tail, &y, &tip); err != nil {
			t.Fatalf("discontinuous shaft for %+v: %s", tt, svg)
		}
		dir := 1
		if tt.from >= tt.to {
			dir = -1
		}
		if lastY != y || (tail-lastX)*dir <= 0 || tip-tail != dir*graphArrowRun ||
			!strings.Contains(svg, fmt.Sprintf("translate(%d %d) scale(%d 1)", tip, y, dir)) {
			t.Fatalf("misaligned arrow for %+v: %s", tt, svg)
		}
	}
}

func TestCodeGraphCurveImage(t *testing.T) {
	theme := &pencodeTheme{variables: map[string]string{
		"scmGraph-foreground3":                  "#123456",
		"scmGraph-foreground1":                  "#abc123",
		"gitDecoration-addedResourceForeground": "#789abc",
	}}
	edge := graphEdge{from: 0, to: 1, y1: 110, y2: 70, direction: graphDown, lane: 4}
	var view sourceVNodeView
	draw := func(selected int) {
		view.reset()
		edge.render(&view, 0, 0, 1, selected, theme)
		view.nodes()
	}
	draw(-1)
	asset, tint, _ := strings.Cut(edge.curveSrc, "?foreground=")
	if tint != "123456" || !strings.Contains(string(graphCurveSVG(asset)), "M2 46 C88 46 88 6 162 6 H182") {
		t.Fatalf("expected one smooth rising curve with horizontal endpoint tangents: %q", edge.curveSrc)
	}
	draw(0)
	if edge.curveColor != "123456" {
		t.Fatal("outgoing call lost its color on selection")
	}
	draw(1)
	if edge.curveColor != "abc123" {
		t.Fatal("the same edge is incoming when the callee is selected")
	}
	edge.direction = 0
	draw(-1)
	if edge.curveColor != "789abc" {
		t.Fatal("ordinary reference lost its color")
	}
	edge.direction = graphUp
	draw(-1)
	if !strings.HasSuffix(edge.curveSrc, "?foreground=abc123") {
		t.Fatal("incoming call must use a distinct color")
	}
	draw(1)
	if edge.curveColor != "abc123" {
		t.Fatal("incoming call lost its color on selection")
	}
	provider := pencodeIconProvider{root: "../resources/workbench/assets"}
	texture, ok := provider.ResolveHTMLImage(edge.curveSrc, 368, 104)
	if !ok || texture.Width < 368 || texture.Height < 104 {
		t.Fatal("curve did not rasterize at zoomed size")
	}
	defer texture.Dispose()
	if n := testing.AllocsPerRun(50, func() {
		draw(1)
		provider.ResolveHTMLImage(edge.curveSrc, 368, 104)
	}); n != 0 {
		t.Fatalf("warm curve allocated %g times", n)
	}
}

func TestCodeGraphPartiallyVisibleCurves(t *testing.T) {
	g := codeGraph{width: graphPitchX + 120, height: 75, scale: 1, selected: -1}
	g.merge(graphDelta{nodes: []graphNode{
		{file: &graphFile{path: "caller.go", rows: make([]graphLine, 4)}},
		{file: &graphFile{path: "target.go", rows: make([]graphLine, 1)}, column: 1},
	}, sites: []graphSite{{from: 0, to: 1, row: 1}, {from: 0, to: 1, row: 3}}})
	var view sourceVNodeView
	view.reset()
	g.renderPlane(&workspaceModel{}, &view)
	// Only the target is visible, but the two bends have different radii.
	a, b := g.edges[0].curveSrc, g.edges[1].curveSrc
	if a == "" || b == "" || a == b || g.edges[0].lane == g.edges[1].lane {
		t.Fatalf("lost a visible arc: %q, %q", a, b)
	}
}

func TestCodeGraphSharedOffscreenEdges(t *testing.T) {
	file := &graphFile{path: "demo.go", rows: []graphLine{{text: "func Demo() {}", number: 1}}}
	g := codeGraph{width: 1100, height: 700, x: 500, scale: 1, selected: -1}
	delta := graphDelta{nodes: []graphNode{{file: file}}}
	for i := 1; i <= 2000; i++ {
		caller := &graphFile{path: fmt.Sprintf("caller%d.go", i), rows: file.rows}
		delta.nodes = append(delta.nodes, graphNode{file: caller, column: -1})
		delta.sites = append(delta.sites, graphSite{from: i, to: 0, direction: graphUp})
	}
	g.merge(delta)
	var view sourceVNodeView
	m := &workspaceModel{}
	paint := func() { view.reset(); g.renderPlane(m, &view); view.nodes() }
	paint()
	if view.used > 180 || g.cards[2000].numbers != nil {
		t.Fatalf("unbounded fan-in rendered %d elements", view.used)
	}
	if n := testing.AllocsPerRun(50, paint); n != 0 {
		t.Fatalf("warm edges allocated %v times", n)
	}
}

func TestCodeGraphCloseCancelsScan(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	g := &codeGraph{cancel: cancel, output: make(chan graphDelta, 1)}
	m := &workspaceModel{}
	m.sourceControl.Tabs = []*sourceTab{{graph: g, Key: "code-graph"}}
	m.closeSourceTab("code-graph", false)
	if ctx.Err() == nil || g.output != nil || len(m.sourceControl.Tabs) != 0 {
		t.Fatal("scan survived tab closure")
	}
}

func TestCodeGraphCommitSnapshot(t *testing.T) {
	command, err := exec.LookPath("gopls")
	if err != nil {
		t.Skip("gopls unavailable")
	}
	r := sourceTestRepository(t)
	sourceTestWrite(t, r, "go.mod", "module example.com/history\n\ngo 1.26.0\n")
	sourceTestWrite(t, r, "lib.go", "package example\nfunc Changed() int {return 1}\n")
	sourceTestWrite(t, r, "caller.go", "package example\nfunc Historic() int {return Changed()}\n")
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	sourceTestWrite(t, r, "lib.go", "package example\nfunc Changed() int {return 2}\n")
	sourceTestGit(t, r, "commit", "-am", "review")
	hash := sourceTestGit(t, r, "rev-parse", "HEAD")
	sourceTestGit(t, r, "rm", "caller.go")
	sourceTestGit(t, r, "commit", "-m", "remove caller")
	sourceTestWrite(t, r, "lib.go", "package example\nfunc Uncommitted() {}\n")
	before := sourceTestGit(t, r, "status", "--porcelain")
	g := scanGraph(t, r, hash, graphScope{}, languageLaunch{server: extensions.LanguageServer{LanguageServer: peb.LanguageServer{
		Command: command, LanguageID: "go", Selectors: []peb.DocumentSelector{{Match: peb.FileSuffix, Pattern: ".go"}},
	}}})
	if len(g.changes) != 1 || len(g.edges) != 1 || len(g.cards) != 2 || g.nodes[g.edges[0].from].name != "Historic" {
		t.Fatalf("expected historical callers, got %+v, edges %+v, partial %t", g.nodes, g.edges, g.partial)
	}
	f := g.nodes[g.changes[0]].file
	if !strings.Contains(f.previous, "return 1") || !strings.Contains(f.current, "return 2") || sourceTestGit(t, r, "status", "--porcelain") != before {
		t.Fatalf("wrong review pair: %+v", f)
	}
}

func TestCodeGraphSourceFileMenus(t *testing.T) {
	r := sourceTestRepository(t)
	const name = "pkg/a file.go"
	const base = "package demo\nfunc Base() {}\n"
	const committed = "package demo\nfunc Committed() {}\n"
	const staged = "package demo\nfunc Staged() {}\n"
	const working = "package demo\nfunc Working() {}\n"
	sourceTestWrite(t, r, name, base)
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	sourceTestWrite(t, r, name, committed)
	sourceTestWrite(t, r, "other.go", base)
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "update")
	hash := sourceTestGit(t, r, "rev-parse", "HEAD")
	sourceTestWrite(t, r, name, staged)
	sourceTestGit(t, r, "add", ".")
	sourceTestWrite(t, r, name, working)
	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", name)
	app, m, _, state := languageInteractionFixture(t)
	m.languages.servers = nil
	s := m.sourceState()
	click := func(id string) { t.Helper(); editorContextClick(t, app, m, state, id) }
	click("status-source-control")
	sourceWait(t, app, m)
	open := func(group, revision, before, after string) *sourceTab {
		t.Helper()
		fileContextRightClick(t, app, m, state, "sc-open:"+group+":"+url.PathEscape(name))
		if !s.MenuOpen || s.MenuPath != name || s.MenuHash != revision || s.menuGroup != group {
			t.Fatalf("wrong menu for %s: %v %q %q %q", group, s.MenuOpen, s.MenuPath, s.MenuHash, s.menuGroup)
		}
		m.syncTooltip(m.fontResources, time.Now().Add(time.Second))
		if m.tooltip.open {
			t.Fatal("file tooltip must not cover the menu")
		}
		if _, ok := m.fontResources.HTMLNode(m.surface, "sc-use:local"); ok {
			t.Fatal("unexpected merge actions on regular file")
		}
		click("sc-op:code-graph")
		tab := s.activeTab()
		if s.MenuOpen || tab == nil || tab.graph == nil || tab.Root != r.Root || tab.Revision != revision || tab.Preview || !strings.Contains(tab.Path, "a file.go") {
			t.Fatalf("wrong %s file graph: %+v", group, tab)
		}
		g := tab.graph
		deadline := time.Now().Add(10 * time.Second)
		for g.output != nil && time.Now().Before(deadline) {
			languageInteractionStep(t, app)
			time.Sleep(time.Millisecond)
		}
		if g.picker != nil || g.output != nil || len(g.cards) != 1 || g.cards[0].file.path != name {
			t.Fatalf("%s did not open the selected file: %v %q", group, g.files, g.message)
		}
		if f := g.cards[0].file; f.previous != before || f.current != after {
			t.Fatalf("wrong %s diff: %q -> %q", group, f.previous, f.current)
		}
		return tab
	}
	index := open("staged", "", committed, staged)
	languageInteractionStep(t, app)
	card := editorContextBounds(t, m, "cg-node-0")
	var oldX, oldY, newX, newY float32
	for entity, values := range m.fontResources.Query2[scene.Text2D, scene.UIGlobalTransform]() {
		if visible, _ := m.fontResources.Get[scene.Visibility](entity); !visible.Visible {
			continue
		}
		matrix := values.B.Ref().Matrix
		text := values.A.Ref().Value.String()
		switch {
		case strings.Contains(text, "Committed"):
			oldX, oldY = matrix[12], matrix[13]
		case strings.Contains(text, "Staged"):
			newX, newY = matrix[12], matrix[13]
		}
	}
	if oldX <= card.X || newX <= card.X+card.Width/2 || math.Abs(float64(newX-oldX-card.Width/2)) > 3 || oldY != newY {
		t.Fatalf("expected aligned old and new columns in %+v, got (%g,%g) and (%g,%g)", card, oldX, oldY, newX, newY)
	}
	work := open("changes", "", staged, working)
	click("sc-commit:" + hash)
	sourceWait(t, app, m)
	history := open("history", hash, base, committed)
	if history == work || index == work || open("history", hash, base, committed) != history || len(s.Tabs) != 3 {
		t.Fatal("expected separate reusable graph tabs per comparison")
	}
}

func TestCodeGraphCommitMenu(t *testing.T) {
	r := sourceTestRepository(t)
	const name = "resources/main.go"
	const base = "package demo\nfunc Before() {}\n"
	const after = "package demo\nfunc After() {}\n"
	sourceTestWrite(t, r, name, base)
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	first := sourceTestGit(t, r, "rev-parse", "HEAD")
	sourceTestWrite(t, r, name, after)
	sourceTestGit(t, r, "commit", "-am", "next")
	next := sourceTestGit(t, r, "rev-parse", "HEAD")
	sourceTestWrite(t, r, name, "package demo\nfunc Dirty() {}\n")
	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", name)
	app, m, _, state := languageInteractionFixture(t)
	m.languages.servers = nil
	s := m.sourceState()
	click := func(id string) { t.Helper(); editorContextClick(t, app, m, state, id) }
	click("status-source-control")
	sourceWait(t, app, m)
	open := func(hash string) *sourceTab {
		t.Helper()
		fileContextRightClick(t, app, m, state, "sc-commit:"+hash)
		click("sc-op:code-graph")
		tab := s.activeTab()
		if s.MenuOpen || tab == nil || tab.graph == nil || tab.Revision != hash || tab.Preview || !strings.Contains(tab.Path, hash[:8]) {
			t.Fatalf("wrong graph for %s: %+v", hash, tab)
		}
		deadline := time.Now().Add(10 * time.Second)
		for tab.graph.output != nil && time.Now().Before(deadline) {
			languageInteractionStep(t, app)
			time.Sleep(time.Millisecond)
		}
		if len(tab.graph.cards) != 1 || tab.graph.output != nil {
			t.Fatalf("commit graph not loaded: %+v", tab.graph)
		}
		return tab
	}
	one := open(first)
	if f := one.graph.cards[0].file; f.current != base || f.previous != "" || f.rows[0].kind != sourceAdded {
		t.Fatal("initial commit must be compared to an empty tree")
	}
	two := open(next)
	if f := two.graph.cards[0].file; f.current != after || f.previous != base {
		t.Fatal("commit must be compared to its parent")
	}
	click("code-graph")
	if s.activeTab().Revision != "" || s.activeTab().Key != "code-graph" || open(next) != two || len(s.Tabs) != 3 {
		t.Fatal("commit graphs and worktree graph must have distinct stable tabs")
	}
	two.graph.selectNode(0)
	m.sourceChanged()
	languageInteractionStep(t, app)
	click("cg-open")
	sourceWait(t, app, m)
	if tab := s.activeTab(); tab == nil || tab.Kind != "history" || tab.Revision != next || tab.Incoming != after || tab.Local != base {
		t.Fatal("historical node did not open the reviewed revision")
	}
}

func TestCodeGraphMergeFirstParent(t *testing.T) {
	r := sourceTestRepository(t)
	const before = "package example\n\n// Keep enough context to track the rename.\nfunc Price() int { return 1 }\n"
	after := strings.Replace(before, "return 1", "return 2", 1)
	sourceTestWrite(t, r, "old.go", before)
	sourceTestWrite(t, r, "gone.txt", "deleted\n")
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	sourceTestGit(t, r, "switch", "-c", "topic")
	sourceTestGit(t, r, "mv", "old.go", "new.go")
	sourceTestWrite(t, r, "new.go", after)
	sourceTestGit(t, r, "rm", "gone.txt")
	sourceTestGit(t, r, "commit", "-am", "change")
	sourceTestGit(t, r, "switch", "main")
	sourceTestWrite(t, r, "main.txt", "only on main\n")
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "main")
	sourceTestGit(t, r, "merge", "--no-ff", "topic", "-m", "merge")
	g := scanGraph(t, r, sourceTestGit(t, r, "rev-parse", "HEAD"), graphScope{paths: []string{"gone.txt", "new.go"}})
	id, renamed := g.files["new.go"]
	gone, deleted := g.files["gone.txt"]
	if len(g.cards) != 2 || !renamed || !deleted {
		t.Fatalf("incorrect merge files: %v", g.files)
	}
	if f := g.cards[id].file; f.previousPath != "old.go" || f.previous != before || f.current != after {
		t.Fatalf("lost pre-rename version: %+v", f)
	}
	if f := g.cards[gone].file; !f.deleted || f.previous != "deleted\n" || f.current != "" {
		t.Fatalf("lost removed file: %+v", f)
	}
}
