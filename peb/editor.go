package peb

import "unicode/utf8"

type DocumentSelector struct {
	Pattern string
	// LanguageID overrides a language server's default for this selector.
	LanguageID string
	Match      Match
}

// ComparisonInput is the JSON value of the initial "compare" editor event.
// Paths refer to the workspace host. A missing side has neither a blob nor a
// path. Providers read Git blobs by ID and snapshot working files when opened.
type ComparisonInput struct {
	Root  string         `json:"root"`
	Left  ComparisonSide `json:"left"`
	Right ComparisonSide `json:"right"`
}
type ComparisonSide struct {
	Label string `json:"label"`
	Blob  string `json:"blob,omitempty"`
	Path  string `json:"path,omitempty"`
}

// EditorMessage contains a host-owned document snapshot. Binary files supply
// only Path and Binary=true; this first API permits text edits only.
type EditorMessage struct {
	Editor, Path, Content string
	Event                 EditorEvent
	Binary                bool
}

type EditorEvent struct {
	Kind, Ref, Value, InputType, Data string
	Checked                           bool
	Selected, Anchor, Focus           uint32
}

type EditorBinding struct{ Ref, Kind string }

// A nil View preserves the retained DOM, caret and scroll. A non-nil View
// replaces the fragment. Content=nil preserves the host document; &"" clears it.
type EditorReply struct {
	View    *EditorView
	Content *string
}

// Extension UI fragments can use img with data-ref and data-pencode-icon="name"
// to reuse a built-in IDE icon with its theme color, raster scale and texture
// cache; omit src. Icons inside anchors or role="link" use textLink.foreground.
// An img with data-ref and data-pencode-file-icon="src/main.go" uses the
// active file icon theme. A trailing slash identifies a folder.
// One visible element per UI surface can request indexed project paths with
// data-ref and data-pencode-search-paths="query". Changes to the query or
// project index deliver a "pathsearch" UI event with the same Ref, the query
// in Value and up to eight NUL-separated relative paths in Data. Folders end
// in "/". UIEvent.Reason carries search errors. Remove the attribute to stop.
// UI surface anchors with data-ref and href open workspace files in permanent editor tabs
// or HTTP(S)/mailto links in the system browser. Relative paths in UI surfaces
// resolve against ActionContext.ProjectPath. File links accept :line[:column]
// and #Lline locations. An explicit click binding takes ownership of the link.
// Native buttons can use role="link" and data-pencode-href for the same navigation.
// pencode-diff:/absolute/path opens the host Source Control comparison for the
// file's current changes (working tree, staged, or merge), using its preview tab.
// EditorTab and Panel fragments can use data-pencode-layout="fill" without host
// padding or scrolling. A fill Panel supplies its own header; reserve 40px on
// the header's right for the workbench close button. An element with data-ref and
// data-pencode-scroll="end" follows new output until the user scrolls up;
// changing its data-pencode-scroll-key reveals the end of a different transcript.
// data-pencode-scroll="preserve" retains another scroll area's position while
// its data-pencode-scroll-key stays the same.
// A scroll container with data-ref and data-pencode-selectable supports native
// text selection, copy/select-all shortcuts, and the text context menu.
// Copy retains paragraph breaks, explicit br elements and preformatted text.
// Other containers with CSS white-space:pre-wrap can opt into preserving source
// whitespace when copied with data-pencode-preserve-whitespace.
// A custom editor container with data-ref and data-pencode-searchable enables
// the host find bar for its rendered text, including highlight and navigation.
// Find in a rendered view is read-only; replacement applies to source editors.
// An empty div with data-ref and data-pencode-grid carries an HTML-escaped JSON
// sparse grid: rows/columns (counts), rowHeight/columnWidth (pixels), optional
// rowSizes/columnSizes ([oneBasedIndex,pixels] overrides), styles (CSS strings),
// and cells ([row,column,text,styleIndex] tuples sorted by row then column).
// Within a searchable/selectable custom editor, the host mounts only the visible
// two-axis window plus overscan. Find indexes every value and reveals unmounted
// matches; selection/copy retains data offsets when cells are unmounted. Copy
// emits TSV data without row/column headings. Use .pencode-grid-cell and
// .pencode-grid-header CSS to style cells/headings. Row numbers stay pinned
// to the left edge of the scroll container during horizontal scrolling.
// In a searchable/selectable grid, data-pencode-highlight-cells highlights the
// clicked cell. With data-pencode-highlight-rows, click or drag row headers,
// Shift-click to extend, or Ctrl/Cmd-click to toggle rows. Copy emits selected
// rows in sheet order. Right-click a single selected row to pin it at its
// current vertical position or unpin it. Highlighted cells expose aria-selected="true".
// data-pencode-autofit-rows lets cells with explicit line breaks or pre-wrap
// increase their row's height after native layout. Saved row heights are minimums.
// A CompareWith view can emit two grids in separate scroll containers with
// identical axes. The host synchronizes their viewports. Set reveal:[row,column]
// on the first grid to navigate both panes to a one-based cell address.
// An optional grid source string defers cell transfer. The host sends internal
// EditorEvent{Kind:"grid",Ref:source,Value:JSON} requests with integer request,
// offset (UTF-8 bytes), firstRow/endRow and firstColumn/endColumn (half-open,
// one-based), plus all and metadata booleans. all loads a complete sparse index
// only for find/copy/select-all; metadata requests styles and size overrides.
// Reply with a standalone div whose data-pencode-grid-chunk is escaped JSON:
// {source,request,offset,done,data}, where data is base64 for up to 64 KiB of a
// UTF-8 JSON stream containing cells and optionally styles/rowSizes/columnSizes.
// The host requests consecutive offsets until done, then applies atomically;
// stale source/request IDs are discarded. Supply a new source on reload/switch.
// The 2 MiB per-view and 4 MiB message limits still apply to every reply.
// A button with data-ref and data-pencode-copy="text" copies that exact text to
// the local clipboard on click. An explicit click binding overrides this action.
// A container with data-ref and data-pencode-region updates its children
// independently. Changes confined to regions preserve the surrounding DOM,
// including native input focus and selection. Nested regions update together.
// A container with data-ref and data-pencode-focus="input-ref" focuses the
// named control when its blank area is clicked, preserving child control focus.
// A textarea with data-ref and data-pencode-autosize grows with its native text
// layout. Use border-box sizing and CSS min/max-height to bound its height.
// data-pencode-submit-on-enter="form" submits the named form binding on Enter;
// Shift+Enter inserts a newline, and IME confirmation keeps its native behavior.
// data-pencode-completion="true" routes unmodified Up/Down, Enter/Tab and Escape
// to EditorEvent{Kind:"completion", Ref:inputRef, Data:action}, with action
// "previous", "next", "accept" or "dismiss", and the current text/selection.
// data-pencode-caret="runeOffset:revision" restores focus and a collapsed caret
// when this attribute changes. Use a new revision for each programmatic edit.
// data-pencode-markdown-links displays inline [label](path) references using
// the theme link color and hides their syntax with a one-pixel inset. References
// behave as atomic tokens for selection, arrow navigation and deletion.
// Values, selection offsets, clipboard contents and undo retain Markdown source.
// A text control with data-pencode-paste-images receives images on the paste
// shortcut as Kind:"paste", InputType:"image/png", Data:a PNG data URL, with
// the current Value/Anchor/Focus. Text pastes retain native editing behavior.
// data-pencode-paste-files accepts file pastes and drops. Its optional value
// is the drop container ID. Kind is "paste" or "drop", InputType is "files",
// and Data holds NUL-separated absolute paths on the workspace server.
// A button with data-pencode-action="pick-files" opens the system picker.
// It receives Kind:"pick" with the button ref and the same file payload,
// without a text snapshot. Cancelling sends no event.
// An asynchronous upload starts with InputType:"upload". Its result shares
// the same UIEvent.Reason identifier and omits the initial text and selection.
// InputType:"error" reports a file transfer or selection failure in Data.
type EditorView struct {
	HTML, CSS string
	Events    []EditorBinding
}

func boolNumber(v bool) uint32 {
	if v {
		return 1
	}
	return 0
}
func (d *decoder) boolean() bool {
	n := d.number()
	if n > 1 {
		d.err = ErrProtocol
	}
	return n == 1
}

const MaxDocument = 2 << 20

func (e *encoder) text(s string) {
	if len(s) > MaxDocument || !utf8.ValidString(s) || len(e.data)+4+len(s) > MaxPayload {
		e.err = ErrProtocol
		return
	}
	e.number(uint32(len(s)))
	if e.err == nil {
		e.data = append(e.data, s...)
	}
}

func (d *decoder) text() string {
	n := d.number()
	if d.err != nil {
		return ""
	}
	if n > MaxDocument || n > uint32(len(d.data)) || !utf8.Valid(d.data[:n]) {
		d.err = ErrProtocol
		return ""
	}
	s := string(d.data[:n])
	d.data = d.data[n:]
	return s
}

func EncodeEditorMessage(dst []byte, v EditorMessage) ([]byte, error) {
	e := encoder{data: dst[:0]}
	e.str(v.Editor)
	e.str(v.Path)
	e.text(v.Content)
	e.number(boolNumber(v.Binary))
	encodeEvent(&e, v.Event)
	return e.data, e.err
}

func DecodeEditorMessage(data []byte) (EditorMessage, error) {
	if len(data) > MaxPayload {
		return EditorMessage{}, ErrProtocol
	}
	d := decoder{data: data}
	v := EditorMessage{Editor: d.str(), Path: d.str(), Content: d.text(), Binary: d.boolean()}
	v.Event = decodeEvent(&d)
	return v, d.done()
}

func EncodeEditorReply(dst []byte, v EditorReply) ([]byte, error) {
	e := encoder{data: dst[:0]}
	encodeView(&e, v.View)
	e.number(boolNumber(v.Content != nil))
	if v.Content != nil {
		e.text(*v.Content)
	}
	return e.data, e.err
}

func DecodeEditorReply(data []byte) (EditorReply, error) {
	if len(data) > MaxPayload {
		return EditorReply{}, ErrProtocol
	}
	d := decoder{data: data}
	var v EditorReply
	v.View = decodeView(&d)
	if d.boolean() {
		content := d.text()
		v.Content = &content
	}
	return v, d.done()
}

func encodeEvent(e *encoder, v EditorEvent) {
	e.str(v.Kind)
	e.str(v.Ref)
	e.text(v.Value)
	e.str(v.InputType)
	e.text(v.Data)
	e.number(boolNumber(v.Checked))
	e.number(v.Selected)
	e.number(v.Anchor)
	e.number(v.Focus)
}
func decodeEvent(d *decoder) EditorEvent {
	return EditorEvent{Kind: d.str(), Ref: d.str(), Value: d.text(), InputType: d.str(), Data: d.text(), Checked: d.boolean(), Selected: d.number(), Anchor: d.number(), Focus: d.number()}
}

func encodeView(e *encoder, v *EditorView) {
	e.number(boolNumber(v != nil))
	if v != nil {
		e.text(v.HTML)
		e.text(v.CSS)
		e.count(len(v.Events))
		for _, event := range v.Events {
			e.str(event.Ref)
			e.str(event.Kind)
		}
	}
}
func decodeView(d *decoder) *EditorView {
	var v *EditorView
	if d.boolean() {
		v = &EditorView{HTML: d.text(), CSS: d.text(), Events: make([]EditorBinding, d.count())}
		for i := range v.Events {
			v.Events[i] = EditorBinding{d.str(), d.str()}
		}
	}
	return v
}
