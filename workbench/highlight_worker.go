package workbench

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
	"unsafe"

	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/syntax"
	"github.com/onix-engine/onix/text/piecetree"
	engineui "github.com/onix-engine/onix/ui"
	"github.com/pencode-labs/pencode/client"
)

type highlightDocument interface {
	UpdateSnapshot(string, piecetree.Snapshot) error
	PaintedTokens(*syntax.Theme, *syntax.Definitions) syntax.TokenSet
	Close()
}

type editorPaneHighlighter struct {
	worker  *latestWorker[pencodeHighlightJob, pencodeHighlightResult]
	cancel  context.CancelFunc
	pending *editorPane
}

type pencodeHighlightJob struct {
	theme             *syntax.Theme
	file              *openFile // Identity only; the worker never dereferences UI state.
	sourceDoc         *sourceHighlight
	backend           *client.Client
	definitions       *syntax.Definitions
	documentText      piecetree.Snapshot
	lineInfoFormat    string
	diffBase          string
	path              string
	source            string
	revision          uint64
	lines, characters int
	lineStyles        bool
	counted           bool
	diff              bool
	snapshot          bool
	release           bool
}

type pencodeHighlightResult struct {
	err          error
	diffErr      error
	lineInfo     string
	diffInline   sourceInlineDiffer
	spans        []scene.TextSpan2D
	lineStarts   []int
	sourceStyles []string
	brackets     pencodeBracketBuilder
	job          pencodeHighlightJob
	diffView     sourceDiffView
	lines        int
	characters   int
}

func resetPencodeHighlightResult(result *pencodeHighlightResult) {
	spans := result.spans[:0]
	lineStarts := result.lineStarts[:0]
	clear(result.sourceStyles)
	styles := result.sourceStyles[:0]
	// Returned diff storage is exclusively owned again. Release document and
	// inline-style references immediately while retaining its reusable capacity.
	clear(result.diffView.Rows)
	clear(result.diffView.changes)
	result.diffView.Rows = result.diffView.Rows[:0]
	result.diffView.changes = result.diffView.changes[:0]
	result.diffView.Blocks = result.diffView.Blocks[:0]
	// Bound both exchanged result buffers, including storage returned by a tab.
	diffBytes := cap(result.diffView.Rows)*int(unsafe.Sizeof(sourceDiffRow{})) + cap(result.diffView.changes)*int(unsafe.Sizeof(sourceInlineChange{})) + cap(result.diffView.Blocks)*int(unsafe.Sizeof(sourceDiffBlock{}))
	for _, layout := range result.diffView.Layouts {
		diffBytes += cap(layout.Offsets) * int(unsafe.Sizeof(int(0)))
	}
	if diffBytes > 1<<20 {
		result.diffView = sourceDiffView{}
	}
	inline := &result.diffInline
	clear(inline.changes)
	inline.changes = inline.changes[:0]
	inlineBytes := cap(inline.matches)*4 + cap(inline.changes)*int(unsafe.Sizeof(sourceInlineChange{}))
	for _, runes := range inline.runes {
		inlineBytes += cap(runes) * int(unsafe.Sizeof(sourceInlineRune{}))
	}
	if inlineBytes > 1<<20 {
		*inline = sourceInlineDiffer{}
	}
	if cap(lineStarts) > pencodeHighlightCacheSpareLimit {
		lineStarts = nil
	}
	brackets := pencodeBracketBuilder{items: result.brackets.items[:0], stack: result.brackets.stack[:0]}
	if cap(spans)+cap(brackets.items)+cap(brackets.stack) > pencodeHighlightCacheSpanLimit {
		spans = nil
		styles = nil
		brackets = pencodeBracketBuilder{}
	}
	*result = pencodeHighlightResult{spans: spans, lineStarts: lineStarts, sourceStyles: styles, brackets: brackets, diffView: result.diffView, diffInline: result.diffInline}
}

// Estimate how many neighboring tokens will share a span without walking the
// whole document twice. An underestimate just falls back to append growth.
func pencodeSpanCapacity(tokens syntax.TokenSet) int {
	const sample = 256
	n := len(tokens.Ranges)
	if n <= sample {
		return n
	}
	breaks := 0
	prev := tokens.Ranges[0]
	for _, r := range tokens.Ranges[1 : sample+1] {
		if prev.End != r.Start || tokens.Kinds[prev.Kind].Style.Foreground != tokens.Kinds[r.Kind].Style.Foreground {
			breaks++
		}
		prev = r
	}
	return int(min(1+(int64(n-1)*int64(breaks)+sample-1)/sample, pencodeHighlightCacheSpanLimit))
}

func processPencodeHighlight(document highlightDocument, job pencodeHighlightJob, result *pencodeHighlightResult) bool {
	if job.release {
		document.Close()
		// Idle maintenance also drops reusable buffers for oversized documents.
		*result = pencodeHighlightResult{}
		return false
	}
	source := job.documentText
	if job.file == nil {
		source = snapshotText(job.source)
	}
	result.job = job
	if job.snapshot {
		// Immutable panes have their own lexical state; discard the preceding
		// document before processing them and release state after painting.
		document.Close()
		defer document.Close()
	}
	languagePath := job.path
	if strings.EqualFold(path.Ext(languagePath), ".svg") {
		languagePath = "xml"
	}
	result.err = document.UpdateSnapshot(languagePath, source)
	var tokens syntax.TokenSet
	if result.err == nil {
		tokens = document.PaintedTokens(job.theme, job.definitions)
	}
	if job.counted && job.sourceDoc == nil {
		result.lines, result.characters = job.lines, job.characters
		if result.err == nil {
			offset := 0
			for part := range source.Chunks(0, source.Len()) {
				for i := 0; i < len(part); i++ {
					switch part[i] {
					case '(', ')', '[', ']', '{', '}':
						result.brackets.add(source, tokens, offset+i, rune(part[i]))
					}
				}
				offset += len(part)
			}
		}
	} else {
		result.lines = 1
		if job.lineStyles {
			result.lineStarts = append(result.lineStarts, 0)
		}
		offset := 0
		for part := range source.Chunks(0, source.Len()) {
			for local, character := range part {
				position := offset + local
				if job.sourceDoc == nil && result.err == nil {
					result.brackets.add(source, tokens, position, character)
				}
				result.characters++
				if character == '\n' {
					result.lines++
					if job.lineStyles {
						result.lineStarts = append(result.lineStarts, position+1)
					}
				}
			}
			offset += len(part)
		}

	}
	format := job.lineInfoFormat
	if format == "" {
		format = "行 %d · %d 字符"
	}
	result.lineInfo = fmt.Sprintf(format, result.lines, result.characters)
	if job.diff {
		job.source = source.String()
		var patch []byte
		patch, result.diffErr = job.backend.Diff(context.Background(), job.diffBase, job.source)
		if result.diffErr == nil {
			alignSourceDiffInto(&result.diffView, &result.diffInline, job.diffBase, job.source, string(patch))
		}
	}
	if result.err == nil {
		if cap(result.spans) < len(tokens.Ranges) || job.lineStyles && cap(result.sourceStyles) < len(tokens.Ranges) {
			n := pencodeSpanCapacity(tokens)
			result.spans = slices.Grow(result.spans, n)
			if job.lineStyles {
				result.sourceStyles = slices.Grow(result.sourceStyles, n)
			}
		}
		for _, r := range tokens.Ranges {
			color := pencodeSyntaxColor(tokens.Kinds[r.Kind].Style.Foreground)
			count := len(result.spans)
			result.spans = appendPencodeSpan(result.spans, scene.TextSpan2D{
				Start: int(r.Start), End: int(r.End), Color: color,
			})
			if job.lineStyles && len(result.spans) > count {
				// Reuse the palette's foreground declaration for every occurrence.
				foreground, _, _ := strings.Cut(tokens.Kinds[r.Kind].CSS, ";")
				result.sourceStyles = append(result.sourceStyles, foreground)
			}
		}
	}
	return true
}

func fileHighlightJob(file *openFile) pencodeHighlightJob {
	job := pencodeHighlightJob{file: file, path: file.Path, documentText: file.snapshot()}
	if file.buffer.MatchesSnapshot(file.snapshot()) {
		job.counted, job.lines, job.characters = true, file.buffer.Lines(), file.buffer.Runes()
	}
	return job
}

func (model *workspaceModel) submitHighlight(file *openFile) {
	model.submitHighlightJob(fileHighlightJob(file))
}

func (model *workspaceModel) newHighlightWorker() (*latestWorker[pencodeHighlightJob, pencodeHighlightResult], context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	document := model.backend.NewSyntax(ctx)
	worker := newLatestWorker(func(job pencodeHighlightJob, result *pencodeHighlightResult) bool {
		return processPencodeHighlight(document, job, result)
	}, resetPencodeHighlightResult, document.Close, model.backgroundWake())
	return worker, cancel
}

func (model *workspaceModel) submitHighlightJob(job pencodeHighlightJob) {
	if !model.backendConnected() {
		return
	}
	if model.highlightWorker == nil {
		model.highlightWorker, model.highlightCancel = model.newHighlightWorker()
	}
	model.syntaxMemoryDue = time.Time{}
	model.highlightRevision++
	job.lineInfoFormat = model.tr("行 %d · %d 字符")
	job.backend = model.backend
	job.theme, job.definitions, job.revision = model.syntaxTheme, model.syntaxDefinitions, model.highlightRevision
	model.highlightRequest = job
	model.highlightWorker.submit(model.highlightRequest)
}

func (model *workspaceModel) pollHighlight() bool {
	if model.highlightWorker == nil {
		return false
	}
	changed := false
	model.highlightWorker.poll(func(result *pencodeHighlightResult) {
		job := result.job
		if job.revision == model.highlightRevision {
			// Even a rejected result has finished. An edit/undo during debounce
			// may restore the same source and must be allowed to submit it again.
			model.highlightRequest = pencodeHighlightJob{}
		}
		if job.sourceDoc != nil {
			changed = model.acceptSourceHighlight(result) || changed
			return
		}
		file := model.activeFile()
		if job.revision != model.highlightRevision || file == nil || file != job.file ||
			file.Path != job.path || file.snapshot() != job.documentText || model.syntaxTheme != job.theme ||
			model.syntaxDefinitions != job.definitions || !model.textEditorActive() || model.highlightPending {
			return
		}
		model.cacheFileHighlight(result, nil)
		model.highlightedPath, model.highlightedContent, model.highlighted = job.path, job.documentText, true
		model.highlightScratch, result.spans = result.spans, model.highlightScratch
		index := &model.editor.brackets
		index.source, index.paint = job.documentText, pencodeOverlayKey{}
		index.items, result.brackets.items = result.brackets.items, index.items
		model.highlightPaintRevision++
		model.lineCount, model.characterCount = result.lines, result.characters
		model.lineInfo = result.lineInfo
		format := model.tr("行 %d · %d 字符")
		if job.lineInfoFormat != format {
			model.lineInfo = fmt.Sprintf(format, result.lines, result.characters)
		}
		// Retire references from the live field before returning the previous
		// paint buffer to the worker, which may start another tokenization immediately.
		if model.fontResources != nil {
			if value := model.fontResources.Mut[scene.Text2D](model.editor.text); value != nil {
				field, _ := model.fontResources.Get[engineui.TextField](model.editor.control)
				model.editor.syncHighlight(value, field, model)
			}
		}
		model.scheduleSyntaxMemoryRelease()
		changed = true
	})
	return changed
}

func (m *workspaceModel) cacheFileHighlight(result *pencodeHighlightResult, pane *editorPane) {
	job := result.job
	if result.err != nil && pane == nil {
		m.status = fmt.Sprintf(m.tr("语法解析失败：%v"), result.err)
		return
	}
	if m.highlightCache == nil {
		m.highlightCache = &pencodeHighlightCache{}
	}
	// When visible files exceed the cache budget, keep just the pane's spans
	// locally so they cannot repeatedly evict one another. Remember failed
	// snapshots too, to avoid submitting them on every frame.
	if pane != nil && (result.err != nil || m.highlightCache.spans+len(result.spans)+len(result.brackets.items) > pencodeHighlightCacheSpanLimit) {
		pane.paint = &pencodeHighlightCacheEntry{file: job.file, source: job.documentText, theme: job.theme, definitions: job.definitions, spans: result.spans}
		result.spans = nil
		return
	}
	m.highlightCache.put(pencodeHighlightCacheEntry{
		file: job.file, source: job.documentText, theme: job.theme, definitions: job.definitions,
		spans: result.spans, brackets: result.brackets.items, lines: result.lines, characters: result.characters,
		lineInfo: result.lineInfo, lineInfoFormat: job.lineInfoFormat,
	})
}

func (model *workspaceModel) releaseSyntaxWorker() {
	model.highlightRevision++
	model.highlightRequest = pencodeHighlightJob{}
	if model.highlightWorker != nil {
		model.highlightWorker.submit(pencodeHighlightJob{release: true})
	}
}

func (model *workspaceModel) closeHighlightWorker() {
	if h := &model.paneHighlight; h.worker != nil {
		h.cancel()
		h.worker.close()
		*h = editorPaneHighlighter{}
	}
	if model.highlightWorker != nil {
		if model.highlightCancel != nil {
			model.highlightCancel()
		}
		model.highlightWorker.close()
		model.highlightWorker = nil
	}
	model.highlightRequest = pencodeHighlightJob{}
}
