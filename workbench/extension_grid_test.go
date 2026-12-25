package workbench

import (
	"fmt"
	"html"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	uinode "github.com/onix-engine/onix/scene/node"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

func TestOfficeVirtualGridScrollSearchAndCopy(t *testing.T) {
	app, m, _, keys := languageInteractionFixture(t)
	w, file := m.fontResources, m.activeFile()
	file.Name = "virtual.xlsx"
	provider := &extensions.Editor{Action: peb.Action{ID: "extensions/office-viewer/office", Default: true, Selectors: []peb.DocumentSelector{{Match: peb.FileSuffix, Pattern: ".xlsx"}}}}
	m.customEditors = append(m.customEditors, provider)
	m.editorGeneration++
	file.editorID, file.editorGeneration = provider.ID, 0
	doc := &pencodeCustomDocument{model: m, file: file, project: m.activeProjectState(), provider: provider}
	m.customDocuments = map[*openFile]*pencodeCustomDocument{file: doc}
	css, err := os.ReadFile("../extensions/office-viewer/resources/viewer.css")
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"rows":10000,"columns":200,"rowHeight":21,"columnWidth":64,"rowSizes":[[5000,42],[10000,41]],"columnSizes":[[150,180]],"styles":["","text-align:center;vertical-align:middle;","white-space:pre-wrap;overflow-wrap:break-word;","vertical-align:bottom;"],"cells":[[1,1,"repeat",0],[1,3,"alpha  beta",0],[2,2,"copy-end",0],[3,1,"wrapped words across lines",2],[110,12,"pin-test",0],[5000,150,"中文🙂 far-target",1],[10000,200,"repeat\nmiddle\nend",3]]}`
	view := &peb.EditorView{HTML: `<section class="office-viewer"><header class="office-toolbar">Sheet</header><article class="office-content workbook" data-ref="office-content" data-pencode-selectable data-pencode-searchable data-pencode-preserve-whitespace><div class="sheet-grid" data-ref="grid" data-pencode-highlight-rows data-pencode-highlight-cells data-pencode-autofit-rows data-pencode-grid="` + html.EscapeString(payload) + `"></div></article></section>`, CSS: string(css)}
	if err := doc.setView(view); err != nil {
		t.Fatal(err)
	}
	markPencodeRootDirtyByModel(w, m)
	step := func() {
		for range 4 {
			languageInteractionStep(t, app)
		}
	}
	step()
	g := doc.grid
	if g == nil || g.component == 0 || g.area == 0 {
		t.Fatalf("missing grid: %+v", g)
	}
	textPosition := func(label string) [2]float32 {
		t.Helper()
		for _, values := range w.Query2[scene.Text2D, scene.UIGlobalTransform]() {
			if values.A.Ref().Value.String() == label {
				matrix := values.B.Ref().Matrix
				return [2]float32{matrix[12], matrix[13]}
			}
		}
		t.Fatalf("missing worksheet text %q", label)
		return [2]float32{}
	}
	title := textPosition("Sheet")
	header := textPosition("10")
	viewport, ok := w.HTMLNode(m.surface, "custom-editor")
	if !ok {
		t.Fatal("missing editor viewport")
	}
	outerArea, _ := viewport.ScrollContainer()
	if outerArea == g.area {
		t.Fatal("worksheet must scroll independently of its toolbar")
	}
	for _, position := range [][2]float32{{-17, 0}, {-640, 0}, {0, -2100}, {-640, -2100}, {0, 0}} {
		w.Mut[scene.UIScroll](g.area).Position = position
		step()
		if got := textPosition("Sheet"); got != title {
			t.Fatalf("scroll %v moved the worksheet toolbar: %v, want %v", position, got, title)
		}
		row := 10 + int(-float64(position[1])/g.rows.step)
		if got := textPosition(fmt.Sprint(row)); got != header {
			t.Fatalf("scroll %v placed row %d at %v, want %v", position, row, got, header)
		}
	}
	project := m.activeProjectState()
	code := &openFile{Path: "other.go", Name: "other.go", contentSnapshot: snapshotText("package other")}
	project.Files[code.Path] = code
	project.Tabs = append(project.Tabs, code.Path)
	markPencodeRootDirtyByModel(w, m)
	step()
	for _, want := range [][2]float32{{-640, -2100}, {-960, -4200}} {
		w.Mut[scene.UIScroll](g.area).Position = want
		step()
		editorContextClick(t, app, m, keys, fileTabID(project, code.Path))
		if m.activeFile() != code {
			t.Fatal("code tab did not become active")
		}
		editorContextClick(t, app, m, keys, fileTabID(project, file.Path))
		if got := w.Ref[scene.UIScroll](g.area); m.activeFile() != file || got == nil || got.Position != want {
			t.Fatalf("worksheet scroll after returning to tab = %+v, want %v", got, want)
		}
		if g.firstRow == 0 || g.firstColumn == 0 {
			t.Fatalf("worksheet window returned to the origin: row %d, column %d", g.firstRow, g.firstColumn)
		}
	}
	w.Mut[scene.UIScroll](g.area).Position = [2]float32{}
	step()
	cellID := func(r, c int) string { return fmt.Sprintf("%s/cell/%d/%d", g.id, r, c) }
	if _, ok := w.HTMLNode(m.surface, cellID(5000, 150)); ok {
		t.Fatal("offscreen cell was mounted")
	}
	verify := func() {
		t.Helper()
		scroll := w.Ref[scene.UIScroll](g.area)
		if scroll.ContentSize[0] < float32(g.columns.offset(g.columns.count)) || scroll.ContentSize[1] < float32(g.rows.offset(g.rows.count)) {
			t.Fatalf("truncated grid extent: %+v", scroll)
		}
		count := len(g.nodes) + len(g.headers) - 1
		if count <= 0 || count > 2500 {
			t.Fatalf("window not bounded: %d rows=%d..%d cols=%d..%d", count, g.firstRow, g.endRow, g.firstColumn, g.endColumn)
		}
		if _, ok := g.node.Attr("data-pencode-grid"); ok || len(g.node.Children) != 0 {
			t.Fatal("template retained full grid payload or children")
		}
	}
	verify()
	var wrappedTop, wrappedBottom float32
	// Fit the entire wrapped cell and move the next row below it.
	for _, values := range w.Query2[scene.Text2D, scene.UIGlobalTransform]() {
		if values.A.Ref().Value.String() == "wrapped" {
			wrappedTop = values.B.Ref().Matrix[13]
		}
		if values.A.Ref().Value.String() == "lines" {
			wrappedBottom = values.B.Ref().Matrix[13]
		}
	}
	if wrappedBottom <= wrappedTop {
		t.Fatal("explicit cell wrapping was lost")
	}
	if height := g.rows.offset(4) - g.rows.offset(3); height < 81 {
		t.Fatalf("the wrapped row did not expand: %gpx", height)
	}
	if n := testing.AllocsPerRun(100, func() { m.syncCustomGrid(w) }); n != 0 {
		t.Fatalf("stable grid allocated %g", n)
	}
	cellPoint := func(row, column int) (float64, float64) {
		t.Helper()
		node, ok := w.HTMLNode(m.surface, cellID(row, column))
		bounds, valid := node.Bounds()
		if !ok || !valid {
			t.Fatalf("missing cell %d,%d", row, column)
		}
		// Click the padding, away from any cell text.
		scroll := w.Ref[scene.UIScroll](g.area)
		zoom := float64(m.settings.Zoom) / 100
		x := float64(bounds.X+bounds.Width-4) * zoom
		if column != 0 {
			x += float64(scroll.Position[0]) * zoom
		}
		y := float64(bounds.Y+bounds.Height/2+scroll.Position[1]) * zoom
		return x, y
	}
	clickCell := func(row, column int) {
		t.Helper()
		x, y := cellPoint(row, column)
		keys.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
		languageInteractionStep(t, app)
		keys.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x, Y: y})
		step()
	}
	checkRow := func(row, selectedColumn int) {
		t.Helper()
		for c := 0; c < g.endColumn; c = max(c+1, g.firstColumn) {
			node, ok := w.HTMLNode(m.surface, cellID(row, c))
			value, _ := node.Attribute("aria-selected")
			selected := selectedColumn == 0 || c == selectedColumn
			if !ok || (value == "true") != selected {
				t.Fatalf("cell %d,%d aria-selected = %q, want selected %v", row, c, value, selected)
			}
		}
	}
	primary := input.KeyLeftControl
	if runtime.GOOS == "darwin" {
		primary = input.KeyLeftSuper
	}
	modifiedRow := func(modifier input.KeyCode, row int) {
		keys.Enqueue(input.Event{Kind: input.EventKeyDown, Key: modifier})
		clickCell(row, 0)
		keys.Enqueue(input.Event{Kind: input.EventKeyUp, Key: modifier})
		languageInteractionStep(t, app)
	}
	clickCell(3, 0)
	modifiedRow(input.KeyLeftShift, 1)
	checkRow(1, 0)
	checkRow(2, 0)
	checkRow(3, 0)
	modifiedRow(primary, 2)
	checkRow(1, 0)
	checkRow(2, -1)
	checkRow(3, 0)
	var copied string
	keys.SetClipboard(testClipboardWriter(&copied), nil)
	keys.Enqueue(input.Event{Kind: input.EventKeyDown, Key: primary})
	keys.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyC})
	languageInteractionStep(t, app)
	keys.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyC})
	keys.Enqueue(input.Event{Kind: input.EventKeyUp, Key: primary})
	languageInteractionStep(t, app)
	if copied != "repeat\t\talpha  beta\nwrapped words across lines" {
		t.Fatalf("noncontiguous rows copied %q", copied)
	}
	modifiedRow(primary, 2)
	checkRow(2, 0)
	clickCell(3, 0)
	checkRow(1, -1)
	checkRow(3, 0)
	clickCell(3, 2)
	checkRow(3, 2)
	blank, _ := w.HTMLNode(m.surface, cellID(3, 2))
	bounds, _ := blank.Bounds()
	background := pencodeSyntaxColor(*m.syntaxTheme.Colors.ListActiveSelectionBackground)
	painted := false
	for _, values := range w.Query2[scene.Sprite2D, scene.UIGlobalTransform]() {
		sprite, matrix := values.A.Ref(), &values.B.Ref().Matrix
		if sprite.Shape.Fill == background && matrix[12] == bounds.X && matrix[13] == bounds.Y {
			painted = true
			break
		}
	}
	if !painted {
		t.Fatal("blank cell did not paint the highlight in the theme selection color")
	}
	clickCell(3, 1)
	checkRow(3, 1)
	w.Mut[scene.UIScroll](g.area).Position[0] = -6400
	step()
	w.Mut[scene.UIScroll](g.area).Position[0] = 0
	step()
	checkRow(3, 1)
	clickCell(10, 0)
	checkRow(3, -1)
	checkRow(10, 0)
	w.Mut[scene.UIScroll](g.area).Position[0] = -6400
	step()
	checkRow(10, 0)
	clickCell(10, 103)
	checkRow(10, 103)
	clickCell(10, 0)
	checkRow(10, 0)
	w.Mut[scene.UIScroll](g.area).Position = [2]float32{-640, -2100}
	originalZoom := m.settings.Zoom
	m.settings.Zoom = 150
	markPencodeRootDirtyByModel(w, m)
	step()
	modifiedRow(input.KeyLeftShift, 110)
	checkRow(109, 0)
	checkRow(110, 0)
	checkRow(111, -1)
	if !g.highlight.contains(10) || g.highlight.contains(9) {
		t.Fatal("scrolling lost the starting row of the selection")
	}
	keys.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyEscape})
	languageInteractionStep(t, app)
	keys.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyEscape})
	step()
	checkRow(110, -1)
	clickCell(110, 0)
	checkRow(110, 0)
	dragX, dragY := cellPoint(110, 0)
	togglePin := func() {
		t.Helper()
		keys.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseRight, X: dragX, Y: dragY})
		keys.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseRight, X: dragX, Y: dragY})
		step()
		if !m.inputContext.open || m.inputContext.pinRow != 110 {
			t.Fatalf("missing pin action: %+v", m.inputContext)
		}
		editorContextClick(t, app, m, keys, "input-context-pin-row")
		step()
	}
	headerPos, cellPos := textPosition("110"), textPosition("pin-test")
	nextPos := textPosition("111")
	togglePin()
	if got := textPosition("111"); got != nextPos {
		t.Fatalf("pin shifted the following row from %v to %v", nextPos, got)
	}
	for _, position := range [][2]float32{{-640, -2100}, {-640, -2110}, {-640, -8400}, {-640, 0}, {-3200, -8400}} {
		w.Mut[scene.UIScroll](g.area).Position = position
		step()
		if got := textPosition("110"); got != headerPos {
			t.Fatalf("scroll %v moved pinned header to %v, want %v", position, got, headerPos)
		}
		if position[0] == -640 {
			if got := textPosition("pin-test"); got != cellPos {
				t.Fatalf("scroll %v moved pinned cell to %v, want %v", position, got, cellPos)
			}
			doc.find.bind(w, m)
			if !slices.ContainsFunc(doc.find.text.spans, func(span pencodeExtensionTextSpan) bool {
				return span.value == "pin-test" && span.offset == strings.Index(g.content, "pin-test")
			}) {
				t.Fatalf("search lost pinned text: %+v", doc.find.text.spans)
			}
		}
		checkRow(110, 0)
	}
	if !g.reveal(w, strings.Index(g.content, "pin-test")) {
		t.Fatal("search did not bring the pinned column back into view")
	}
	step()
	if scroll := w.Ref[scene.UIScroll](g.area); scroll.Position[1] != -8400 {
		t.Fatal("searching the pinned row moved the vertical viewport")
	}
	clickCell(411, 0)
	checkRow(110, -1)
	keys.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: dragX, Y: dragY})
	keys.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: dragX, Y: dragY})
	step()
	checkRow(110, 0)
	m.actions.ui.selection.copy(keys)
	if copied != strings.Repeat("\t", 11)+"pin-test" {
		t.Fatalf("copying a pinned row returned %q", copied)
	}
	if n := testing.AllocsPerRun(100, func() { m.syncCustomGrid(w) }); n != 0 {
		t.Fatalf("stable pinned grid allocated %g", n)
	}
	togglePin()
	if _, ok := w.HTMLNode(m.surface, cellID(110, 0)); ok || g.pinnedRow != 0 {
		t.Fatal("unpin did not evict the offscreen row")
	}
	w.Mut[scene.UIScroll](g.area).Position = [2]float32{-640, -2100}
	step()
	keys.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: dragX, Y: dragY})
	languageInteractionStep(t, app)
	dragX, dragY = cellPoint(112, 0)
	keys.Enqueue(input.Event{Kind: input.EventMouseMove, X: dragX, Y: dragY})
	step()
	checkRow(111, 0)
	checkRow(112, 0)
	keys.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: dragX, Y: dragY})
	step()
	clickCell(110, 12)
	checkRow(110, 12)
	checkRow(111, -1)
	m.settings.Zoom = originalZoom
	markPencodeRootDirtyByModel(w, m)
	w.Mut[scene.UIScroll](g.area).Position = [2]float32{}
	step()
	checkRow(10, -1)
	clickCell(1, 0)
	// Use the real pointer path to select across a blank column.
	point := func(label string, caret int) (float64, float64) {
		t.Helper()
		for _, values := range w.Query2[scene.Text2D, scene.UIGlobalTransform]() {
			text := values.A.Ref()
			if text.Value.String() != label {
				continue
			}
			x, y, _, height, ok := scene.TextCaretRect2D(text, text.Value, caret)
			if !ok {
				t.Fatal("missing text geometry")
			}
			if caret > 0 {
				x -= .2
			}
			matrix := values.B.Ref().Matrix
			return float64(matrix[12] + (x+.1)*matrix[0]), float64(matrix[13] + (y+height*.5)*matrix[5])
		}
		t.Fatalf("missing text %q", label)
		return 0, 0
	}
	x, y := point("repeat", 0)
	keys.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseLeft, X: x, Y: y})
	languageInteractionStep(t, app)
	x, y = point("alpha", 5)
	keys.Enqueue(input.Event{Kind: input.EventMouseMove, X: x, Y: y})
	languageInteractionStep(t, app)
	keys.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseLeft, X: x, Y: y})
	languageInteractionStep(t, app)
	if got := m.actions.ui.selection.text(); got != "repeat\t\talpha" {
		t.Fatalf("pointer selected %q", got)
	}
	checkRow(1, 1)
	// Keep selection offsets while their original DOM nodes are evicted.
	selection := &m.actions.ui.selection
	selection.surface, selection.area = doc.selection, g.area
	selection.region = doc.selection.selectables[0].id
	selection.collect(w, doc.selection, "office-content")
	if len(selection.spans) < 3 {
		t.Fatalf("missing initial selection spans: %+v", selection.spans)
	}
	selection.anchorOffset, selection.caretOffset = 0, len("repeat\talpha  beta\ncopy-end")
	if got := selection.text(); got != "repeat\t\talpha  beta\n\tcopy-end" {
		t.Fatalf("sparse TSV copied %q", got)
	}
	// Both axes must move when revealing an unmounted match.
	m.findQuery = "中文🙂 far-target"
	m.runShortcut(w, pencodeShortcutFind)
	markPencodeRootDirtyByModel(w, m)
	for range 10 {
		languageInteractionStep(t, app)
	}
	if len(m.findMatches) != 1 {
		t.Fatalf("whole grid search: %v", m.findMatches)
	}
	if _, ok := w.HTMLNode(m.surface, cellID(5000, 150)); !ok {
		t.Fatalf("search target not mounted: rows=%d..%d cols=%d..%d scroll=%+v", g.firstRow, g.endRow, g.firstColumn, g.endColumn, w.Ref[scene.UIScroll](g.area))
	}
	if node, ok := w.HTMLNode(m.surface, cellID(5000, 150)); ok {
		bounds, _ := node.Bounds()
		if bounds.Width != 180 || bounds.Height != 42 {
			t.Fatalf("saved dimensions lost: %+v", bounds)
		}
	}
	if _, ok := w.HTMLNode(m.surface, cellID(1, 1)); ok {
		t.Fatal("old viewport cell survived eviction")
	}
	verify()
	visible := false
	for _, entity := range doc.find.text.quads {
		if value, ok := w.Get[scene.Visibility](entity); ok && value.Visible {
			visible = true
		}
	}
	if !visible {
		t.Fatalf("target has no search highlight: spans=%+v chunks=%+v", doc.find.text.spans, doc.find.chunks)
	}
	if selection.surface == nil || selection.text() != "repeat\t\talpha  beta\n\tcopy-end" {
		t.Fatal("scrolling discarded selection offsets")
	}
	// Search repeated values at the far end, independently of the mounted text.
	m.findQuery = "repeat"
	m.refreshFindMatches()
	m.findIndex = 1
	doc.find.reveal = true
	step()
	step()
	if len(m.findMatches) != 2 {
		t.Fatalf("repeat matches: %v", m.findMatches)
	}
	lastCell, ok := w.HTMLNode(m.surface, cellID(10000, 200))
	last, valid := lastCell.Bounds()
	if !ok || !valid {
		t.Fatal("last cell bounds are missing")
	}
	if last.Height < 61 || g.rows.offset(10001)-g.rows.offset(10000) != float64(last.Height) {
		t.Fatalf("the last row must fit all three lines: %+v", last)
	}
	verify()
	edge := w.Ref[scene.UIScroll](g.area)
	if !edge.Horizontal || !edge.Vertical || !edge.ScrollbarOverlay || edge.ScrollbarSize <= 0 {
		t.Fatalf("expected visible overlay scrollbars on both axes: %+v", edge)
	}
	gridNode, _ := w.HTMLNode(m.surface, g.id)
	grid, _ := gridNode.Bounds()
	if right := g.originX + (last.X - grid.X) + last.Width + edge.Position[0]; right > edge.ViewportSize[0]-edge.ScrollbarSize {
		t.Errorf("vertical scrollbar covers the last column by %gpx", right-edge.ViewportSize[0]+edge.ScrollbarSize)
	}
	if bottom := g.originY + (last.Y - grid.Y) + last.Height + edge.Position[1]; bottom > edge.ViewportSize[1]-edge.ScrollbarSize {
		t.Errorf("horizontal scrollbar covers the last row by %gpx", bottom-edge.ViewportSize[1]+edge.ScrollbarSize)
	}
	visible = false
	for _, entity := range doc.find.text.quads {
		if v, ok := w.Get[scene.Visibility](entity); ok && v.Visible {
			visible = true
		}
	}
	if !visible {
		t.Fatal("repeated far match lost its offset/highlight")
	}
	if n := testing.AllocsPerRun(100, func() { m.syncCustomGrid(w); m.syncRenderedFind(w); selection.sync(w, m) }); n != 0 {
		t.Fatalf("stable grid/find/selection allocated %g", n)
	}
	// Direct native scrollbar jumps must load blank regions too.
	scroll := w.Mut[scene.UIScroll](g.area)
	scroll.Position[0], scroll.Position[1] = -64*60, -21*2500
	step()
	if g.firstRow > 2500 || g.endRow < 2500 || g.firstColumn > 60 || g.endColumn < 60 {
		t.Fatal("scroll jump did not load blank window")
	}
	verify()
	// Resize/zoom keeps the window bounded and copies all data, including evicted rows.
	m.settings.Zoom = 150
	markPencodeRootDirtyByModel(w, m)
	step()
	verify()
	selection.selectAll()
	if got := selection.text(); !strings.Contains(got, "中文🙂 far-target") || !strings.HasSuffix(got, "repeat\nmiddle\nend") {
		t.Fatal("select all omitted unmounted data")
	}
	// A theme/CSS refresh preserves data offsets; switching worksheets clears them.
	next := *view
	next.CSS += " .pencode-grid-cell { color: #abcdef; }"
	if err := doc.setView(&next); err != nil {
		t.Fatal(err)
	}
	markPencodeRootDirtyByModel(w, m)
	step()
	if selection.surface == nil || selection.grid != doc.grid || !selection.all {
		t.Fatal("style refresh lost virtual selection")
	}
	if doc.grid.highlight.anchor != 1 || doc.grid.highlight.column != 1 {
		t.Fatal("style refresh lost the highlighted cell")
	}
	replacement := next
	replacement.HTML = strings.Replace(view.HTML, "far-target", "new-target", 1)
	if err := doc.setView(&replacement); err != nil {
		t.Fatal(err)
	}
	markPencodeRootDirtyByModel(w, m)
	step()
	if selection.surface != nil || selection.grid != nil {
		t.Fatal("replacing grid retained old selection/data")
	}
	if doc.grid.highlight.anchor != 0 || doc.grid.highlight.column != 0 {
		t.Fatal("replacing grid retained the highlighted cell")
	}
}

func TestGridRowRanges(t *testing.T) {
	var h pencodeGridHighlight
	check := func(want ...int) {
		t.Helper()
		if !slices.Equal(h.rows, want) {
			t.Fatalf("row boundaries = %v, want %v", h.rows, want)
		}
	}
	h.begin(1, 0, false, false)
	h.begin(1048576, 0, false, true)
	check(1, 1048577)
	h.begin(100, 0, true, false)
	h.extend(200)
	check(1, 100, 201, 1048577)
	h.extend(90)
	check(1, 90, 101, 1048577)
	h.begin(95, 0, true, false)
	check(1, 90, 95, 96, 101, 1048577)
	h.begin(102, 0, true, true)
	check(1, 90, 95, 1048577)
	h.begin(1, 0, false, false)
	h.begin(1, 0, true, false)
	check()
	if n := testing.AllocsPerRun(100, func() {
		h.begin(1, 0, false, false)
		h.extend(1048576)
		h.begin(100, 0, true, false)
		h.extend(200)
	}); n != 0 {
		t.Fatalf("warm range selection allocated %g", n)
	}
}

func TestOfficeVirtualGridSparseExtentAndValidation(t *testing.T) {
	parse := func(payload string) (*pencodeVirtualGrid, error) {
		node := uinode.NewElement("div", uinode.Attribute{Name: "data-ref", Value: "grid"}, uinode.Attribute{Name: "id", Value: "pencode-extension-grid"})
		return parsePencodeGrid(node, payload)
	}
	payload := `{"rows":1048576,"columns":16384,"rowHeight":21,"columnWidth":64,"styles":[""],"cells":[[1048576,16384,"last",0]]}`
	g, err := parse(payload)
	if err != nil {
		t.Fatal(err)
	}
	if g.content != "last" || len(g.rows.sizes) != 1 || len(g.columns.sizes) != 1 {
		t.Fatal("sparse extent expanded into dense data")
	}
	if g.columns.offset(16385) != 48+16384*64 || g.rows.offset(1048577) != 22+1048576*21 {
		t.Fatal("incorrect sparse geometry")
	}
	for _, broken := range []string{
		strings.Replace(payload, "1048576,16384", "1048577,16384", 1),
		strings.Replace(payload, `"rowHeight":21`, `"rowHeight":0`, 1),
		strings.Replace(payload, `"styles":[""]`, `"styles":[]`, 1),
		strings.Replace(payload, `"last",0]`, `"last",0,1]`, 1),
		strings.Replace(payload, `"cells":`, `"rowSizes":[[1,20],[1,30]],"cells":`, 1),
	} {
		if _, err := parse(broken); err == nil {
			t.Fatalf("accepted %s", broken)
		}
	}
}

func TestOfficeVirtualGridCopyUsedColumns(t *testing.T) {
	node := uinode.NewElement("div", uinode.Attribute{Name: "data-ref", Value: "grid"}, uinode.Attribute{Name: "id", Value: "pencode-extension-grid"})
	grid, err := parsePencodeGrid(node, `{"rows":100,"columns":26,"rowHeight":21,"columnWidth":64,"styles":[""],"cells":[[3,3,"left",0],[4,2,"🙂 value",0],[4,4,"right",0]]}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := grid.copyText(0, len(grid.content), true); got != "\tleft\n🙂 value\t\tright" {
		t.Fatalf("used column alignment lost: %q", got)
	}
	if got := grid.copyText(1, len(grid.content)-2, false); got != "eft\n\t🙂 value\t\trig" {
		t.Fatalf("partial range lost: %q", got)
	}
	grid.highlight.begin(4, 0, false, false)
	grid.highlight.begin(2, 0, false, true)
	if got := grid.copyRows(); got != "\n\t\tleft\n\t🙂 value\t\tright" {
		t.Fatalf("selected blank row or empty columns lost: %q", got)
	}
}
