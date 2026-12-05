package workbench

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/scene"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

// Start the actual bundled JS provider through the installed-extension transport,
// then drive the SCM tabs and native two-axis viewports.
func TestOfficeComparisonFromSourceControl(t *testing.T) {
	base := "../extensions/office-viewer"
	entry := filepath.Join("dist", "office-viewer.mjs")
	if _, err := os.Stat(filepath.Join(base, entry)); os.IsNotExist(err) {
		t.Skip("build office-viewer first")
	}
	app, m, _, _ := languageInteractionFixture(t)
	pkg := t.TempDir()
	for _, name := range []string{entry, "resources/extension.json", "resources/office.svg", "resources/viewer.css"} {
		data, err := os.ReadFile(filepath.Join(base, name))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(pkg, name)
		if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	_, bundle, err := extensions.Install(t.Context(), m.backend, pkg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bundle.Close)
	m.importEditors(bundle.Editors)
	r := sourceRepository{Root: m.projectPath, Backend: m.backend}
	sourceTestGit(t, r, "init", "-b", "main")
	name := "报价.xlsx"
	write := func(value string) {
		var buf bytes.Buffer
		book := zip.NewWriter(&buf)
		for part, xml := range map[string]string{
			"xl/workbook.xml":            `<workbook><sheets><sheet name="报价" r:id="r1"/></sheets></workbook>`,
			"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="r1" Target="worksheets/sheet1.xml"/></Relationships>`,
			"xl/worksheets/sheet1.xml":   fmt.Sprintf(`<worksheet><sheetData><row r="1"><c r="A1"><v>%s</v></c></row><row r="5000"><c r="AB5000"><v>%s</v></c></row></sheetData></worksheet>`, value, value),
		} {
			f, err := book.Create(part)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.Write([]byte(xml)); err != nil {
				t.Fatal(err)
			}
		}
		if err := book.Close(); err != nil {
			t.Fatal(err)
		}
		sourceTestWrite(t, r, name, buf.String())
	}
	write("10")
	sourceTestGit(t, r, "add", "--", name)
	sourceTestGit(t, r, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "base")
	write("20")
	sourceTestGit(t, r, "add", "--", name)
	write("30")
	s := m.sourceState()
	s.Snapshot = sourceTestSnapshot(t, r)
	wait := func(condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for !condition() {
			languageInteractionStep(t, app)
			if time.Now().After(deadline) {
				var info string
				if tab := s.activeTab(); tab != nil && tab.comparison != nil && tab.comparison.document != nil {
					d := tab.comparison.document
					info = fmt.Sprintf("message=%s grids=%t,%t", d.message, d.grid != nil, d.pairedGrid != nil)
					if d.grid != nil {
						info += fmt.Sprintf(" area=%d left=%q window=%d,%d", d.grid.area, d.grid.content, d.grid.firstRow, d.grid.endRow)
					}
				}
				t.Fatalf("SCM comparison timed out: %s %s", s.Notice, info)
			}
			time.Sleep(time.Millisecond)
		}
	}
	open := func(kind, left, right string) *pencodeCustomDocument {
		t.Helper()
		m.sourceAction("sc-open:" + kind + ":" + name)
		var d *pencodeCustomDocument
		wait(func() bool {
			tab := s.activeTab()
			if tab == nil || tab.Kind != kind || tab.comparison == nil {
				return false
			}
			d = tab.comparison.document
			return d != nil && d.grid != nil && d.pairedGrid != nil && d.grid.content == left && d.pairedGrid.content == right
		})
		return d
	}
	d := open("changes", "20", "30")
	if d.grid.cells[0].style != 1 || d.pairedGrid.cells[0].style != 1 || d.grid.styles[1] == d.pairedGrid.styles[1] {
		t.Fatal("missing side-specific diff colors")
	}
	leftNode, _ := m.fontResources.HTMLNode(m.surface, d.grid.id)
	rightNode, _ := m.fontResources.HTMLNode(m.surface, d.pairedGrid.id)
	l, _ := leftNode.Bounds()
	rr, _ := rightNode.Bounds()
	if rr.X <= l.X || rr.Y != l.Y || d.grid.area == d.pairedGrid.area {
		t.Fatal("grid panes are not side by side", l, rr)
	}
	d.enqueue(peb.EditorEvent{Kind: "click", Ref: "next"})
	d.dispatch()
	wait(func() bool {
		return strings.Contains(d.view.HTML, "AB5000") && d.grid.firstRow > 4900 && d.pairedGrid.firstRow == d.grid.firstRow && d.pairedGrid.firstColumn == d.grid.firstColumn && d.grid.content == "20" && d.pairedGrid.content == "30"
	})
	m.fontResources.Mut[scene.UIScroll](d.pairedGrid.area).Position = [2]float32{0, 0}
	wait(func() bool { return d.grid.firstRow == 0 && d.grid.firstColumn == 0 && d.pairedGrid.firstRow == 0 })
	open("staged", "10", "20")
	hash := sourceTestGit(t, r, "rev-parse", "HEAD")
	s.SelectedHash = hash
	s.CommitFiles, err = r.commitFiles(hash)
	if err != nil {
		t.Fatal(err)
	}
	open("history", "", "10")
}
