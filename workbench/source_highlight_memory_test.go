package workbench

import (
	"slices"
	"testing"

	"github.com/onix-engine/onix/syntax"
	"github.com/onix-engine/onix/text/piecetree"
)

type snapshotHighlightDocument struct {
	syntax.Document
	releases int
	hadState bool
}

func (d *snapshotHighlightDocument) UpdateSnapshot(path string, source piecetree.Snapshot) error {
	d.hadState = len(d.Captures()) != 0
	return d.Document.Update(path, source)
}

func (d *snapshotHighlightDocument) Close() {
	d.releases++
	d.Document.Close()
}

func TestSourceSnapshotHighlightReleasesParser(t *testing.T) {
	theme, _ := syntax.BuiltinTheme("monokai")
	job := pencodeHighlightJob{path: "main.go", source: "package demo\nvar Value = 42\n", theme: theme}
	var document snapshotHighlightDocument
	defer document.Close()
	var result pencodeHighlightResult
	processPencodeHighlight(&document, job, &result)
	if len(document.Captures()) == 0 {
		t.Fatal("editable document lost its incremental state")
	}
	expected := slices.Clone(result.spans)
	resetPencodeHighlightResult(&result)
	job.snapshot, job.sourceDoc = true, &sourceHighlight{}
	processPencodeHighlight(&document, job, &result)
	if document.hadState || len(document.Captures()) != 0 || document.releases != 2 {
		t.Fatal("snapshot borrowed or retained a lexical state")
	}
	if len(expected) == 0 || !slices.Equal(expected, result.spans) || len(result.sourceStyles) != 0 || len(result.lineStarts) != 0 {
		t.Fatal("snapshot lost paint or built unused HTML line styles")
	}
	resetPencodeHighlightResult(&result)
	job.snapshot, job.lineStyles = false, true
	processPencodeHighlight(&document, job, &result)
	if len(document.Captures()) == 0 || len(result.spans) != len(result.sourceStyles) || len(result.lineStarts) != 3 {
		t.Fatal("merge/editor did not restore incremental parsing and HTML paint")
	}
}

func TestSourceDiffReusesFilePaintWithoutSkippingAlignment(t *testing.T) {
	const source = "package demo\nvar Value = 1\n"
	file := &openFile{Path: "main.go", contentSnapshot: snapshotText(source)}
	m := workspaceModel{files: map[string]*openFile{file.Path: file}, activePath: file.Path}
	defer m.closeHighlightWorker()
	settlePencodeHighlight(t, &m)
	tab := &sourceTab{Key: "changes", Kind: "changes", Path: file.Path, Local: source, Result: source, DiffContent: source}
	m.sourceControl.Tabs, m.sourceControl.Active = []*sourceTab{tab}, tab.Key
	renderPencodeHighlight(&m)
	cached, ok := m.highlightCache.get(file, m.syntaxTheme, m.syntaxDefinitions)
	if !ok || m.highlightRequest.sourceDoc != nil {
		t.Fatal("cached comparison submitted a parser job")
	}
	for side := range 2 {
		h := &tab.Highlight[side]
		if !h.ready || h.source != source || !slices.Equal(h.spans, cached.spans) || &h.spans[0] == &cached.spans[0] {
			t.Fatal("comparison did not copy cached paint into owned storage")
		}
	}
	if allocations := testing.AllocsPerRun(100, func() { renderPencodeHighlight(&m); m.pollHighlight() }); allocations != 0 {
		t.Fatalf("cached comparison allocated %g times", allocations)
	}
	// Matching cached text cannot replace the diff job after an edit: aligned
	// rows and revert-block offsets must still be rebuilt for the new content.
	tab.editResult(source + "var Added = 2\n")
	file.contentSnapshot = snapshotText(tab.Result)
	m.highlightCache.put(pencodeHighlightCacheEntry{file: file, source: file.snapshot(), theme: m.syntaxTheme, definitions: m.syntaxDefinitions, spans: cached.spans})
	m.renderSourceHighlight()
	if !m.highlightRequest.diff || m.highlightRequest.snapshot {
		t.Fatal("file paint cache bypassed alignment or discarded the editable parser")
	}
	settleSourceHighlight(t, &m)
	if tab.DiffContent != tab.Result || len(tab.Blocks) != 1 {
		t.Fatal("cached edited text retained stale diff geometry")
	}
	revision := m.highlightRevision
	m.releaseIdleSyntaxMemory(m.syntaxMemoryDue)
	m.renderSourceHighlight()
	if m.highlightRevision != revision+1 || m.highlightRequest.sourceDoc != nil || !tab.Highlight[1].ready {
		t.Fatal("releasing the idle diff parser lost its paint or submitted a new parse")
	}
	m.syntaxTheme, _ = syntax.BuiltinTheme("light-plus")
	m.renderSourceHighlight()
	if m.highlightRequest.sourceDoc != &tab.Highlight[0] || !m.highlightRequest.snapshot {
		t.Fatal("theme change reused stale cached paint")
	}
	settleSourceHighlight(t, &m)
}
