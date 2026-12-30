package workbench

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/output"
)

const (
	outputRowHeight = 26
	outputWindow    = 80
	outputOverscan  = 12
)

type outputView struct {
	click              htmlui.ClickHandler
	theme              *pencodeTheme
	level, cachedLevel output.Level
	errors, warnings   string
	anchor             string
	rows               []output.Record
	list               sourceVNodeView
	stream             output.Stream
	first              int
	expanded           uint64
	anchorY            float32
	raw, noWrap        bool
	dirty, bind        bool
	paused, tail       bool
}

func (v *outputView) filter(query string, reset bool) string {
	if reset || v.stream.Text == "" {
		v.expanded, v.paused = 0, false
	}
	var filtered strings.Builder
	var errors, warnings int
	previous := v.rows
	v.rows = previous[:0]
	for row := range v.stream.Records {
		if !pencodeContainsFold(row.Raw, query) && !pencodeContainsFold(string(row.Level), query) {
			continue
		}
		switch row.Level {
		case output.Error:
			errors++
		case output.Warn:
			warnings++
		}
		if v.level != "" && v.level != row.Level {
			continue
		}
		v.rows = append(v.rows, row)
		if query != "" || v.level != "" {
			filtered.WriteString(row.Raw)
		}
	}
	if len(previous) > len(v.rows) {
		clear(previous[len(v.rows):])
	}
	v.errors, v.warnings = strconv.Itoa(errors), strconv.Itoa(warnings)
	v.dirty, v.tail, v.anchor = true, !v.paused, ""
	last := max(0, len(v.rows)-outputWindow)
	if v.tail {
		v.first = last
	} else {
		v.first = min(v.first, last)
	}
	if query == "" && v.level == "" {
		return v.stream.Text
	}
	return filtered.String()
}

func (m *workspaceModel) renderOutput(view *htmlui.View) {
	p := &m.bottom
	v := &p.logs
	view.Text("output-error-count", v.errors)
	view.Text("output-warning-count", v.warnings)
	view.Attr("output-errors", "aria-pressed", boolAttribute(v.level == output.Error))
	view.Attr("output-warnings", "aria-pressed", boolAttribute(v.level == output.Warn))
	view.Attr("output-wrap", "aria-pressed", boolAttribute(!v.noWrap))
	view.Attr("output-raw", "aria-pressed", boolAttribute(v.raw))
	view.Attr("output-pane", "data-wrap", boolAttribute(!v.noWrap))
	setPanelVisible(view, "output-list", !v.raw && len(v.rows) > 0)
	setPanelVisible(view, "output-content", v.raw)
	setPanelVisible(view, "output-empty", !v.raw && len(v.rows) == 0)
	if v.raw {
		view.Text("output-content", p.outputText)
		return
	}
	if len(v.rows) == 0 {
		label := "当前信息源暂无输出"
		if v.stream.Text != "" {
			label = "没有匹配的日志"
		}
		view.Text("output-empty", m.tr(label))
	}
	if v.dirty || v.theme != m.workbenchTheme {
		v.theme, v.dirty, v.bind = m.workbenchTheme, false, true
		m.buildOutputList(v)
	}
	view.Keyed("output-list", v.list.nodes())
}

func (m *workspaceModel) buildOutputList(v *outputView) {
	b := &v.list
	b.reset()
	spacer := func(key string, count int) {
		if count > 0 {
			b.text("div", key, "", "aria-hidden", "true", "style", "height:"+strconv.Itoa(count*outputRowHeight)+"px")
		}
	}
	spacer("before", v.first)
	end := min(len(v.rows), v.first+outputWindow)
	var last int64
	var clock string
	for _, row := range v.rows[v.first:end] {
		if last != row.Millis || clock == "" {
			last = row.Millis
			clock = time.UnixMilli(last).Format("15:04:05.000")
		}
		id := "output-row-" + strconv.FormatUint(row.ID, 10)
		open := row.ID == v.expanded
		b.openKey("button", row.ID, "type", "button", "class", "output-row", "id", id, "data-level", string(row.Level), "aria-expanded", boolAttribute(open))
		b.open("span", "time", "class", "output-time")
		b.text("span", "seconds", clock[:8])
		b.text("span", "ms", clock[8:], "class", "output-ms")
		b.close()
		b.text("span", "level", string(row.Level), "class", "output-level")
		message := row.Message
		if m.bottom.filter == "" && !open {
			message = compactOutputPaths(message)
		}
		b.open("span", "message", "class", "output-message")
		if split := outputFields(message); split > 0 {
			b.text("span", "summary", message[:split])
			b.text("span", "fields", message[split:], "class", "output-fields")
		} else {
			b.content(message)
		}
		b.close()
		arrow := "icons/chevron-right.svg"
		if open {
			arrow = "icons/chevron-down.svg"
		}
		b.text("img", "arrow", "", "class", "output-arrow", "src", m.themedIcon(arrow, "descriptionForeground"), "alt", "")
		b.close()
		if open {
			b.text("textarea", "original", strings.TrimRight(row.Raw, "\r\n"), "id", "output-detail", "readonly", "", "class", "output-detail", "aria-label", m.tr("原始日志"))
		}
	}
	spacer("after", len(v.rows)-end)
}

// Keep the event readable before a long tail of structured fields.
func outputFields(message string) int {
	if eq := strings.IndexByte(message, '='); eq > 0 {
		if space := strings.LastIndexByte(message[:eq], ' '); space > 0 && space+1 < eq {
			return space
		}
	}
	return 0
}

// Abbreviate only long path tokens. Search, expanded rows and raw mode
// always use the original bytes, including any hidden directory segments.
func compactOutputPaths(message string) string {
	const limit = 52
	if len(message) <= limit || !strings.ContainsAny(message, "/\\") {
		return message
	}
	var b strings.Builder
	start, copied := 0, 0
	for word := range strings.SplitSeq(message, " ") {
		if len(word) > limit && strings.ContainsAny(word, "/\\") {
			left, right := 20, len(word)-20
			for left > 0 && !utf8.RuneStart(word[left]) {
				left--
			}
			for right < len(word) && !utf8.RuneStart(word[right]) {
				right++
			}
			b.WriteString(message[copied : start+left])
			b.WriteString("…")
			copied = start + right
		}
		start += len(word) + 1
	}
	if b.Len() == 0 {
		return message
	}
	b.WriteString(message[copied:])
	return b.String()
}

func (m *workspaceModel) outputRowClick(e *htmlui.PointerEvent) {
	id, _ := e.Target.Attribute("id")
	key, err := strconv.ParseUint(strings.TrimPrefix(id, "output-row-"), 10, 64)
	if err != nil {
		return
	}
	v := &m.bottom.logs
	if v.expanded == key {
		key = 0
	}
	v.expanded, v.dirty, v.tail = key, true, !v.paused
	m.refreshRegion(m.fontResources, pencodeRefreshOutput)
}

// Only the mounted window uses actual wrapped heights. Estimate the offscreen
// rows by their minimum height, preserving a shared row as the window moves.
func (m *workspaceModel) syncOutputScroll(world *module.Content) {
	v := &m.bottom.logs
	if m.bottom.active != pencodePanelOutput || v.raw || v.tail || v.dirty || len(v.rows) == 0 {
		return
	}
	scroll := world.Ref[scene.UIScroll](tabScrollArea(world, m.surface, "output-list"))
	if scroll == nil || scroll.ViewportSize.Y() <= 0 {
		return
	}
	top := max(0, int(-scroll.Position.Y()))
	bottom := max(0, int(scroll.ContentSize.Y()-scroll.ViewportSize.Y())-top)
	v.paused = bottom > 1
	last := len(v.rows) - outputWindow
	if last <= 0 {
		return
	}
	first := v.first
	if first > 0 && top < (first+outputOverscan)*outputRowHeight {
		first = max(0, top/outputRowHeight-outputWindow/3)
	} else if first < last && bottom < (last-first+outputOverscan)*outputRowHeight {
		first = min(last, last-bottom/outputRowHeight+outputWindow/3)
	}
	if first == v.first {
		return
	}
	if index := max(first, v.first); index < min(first, v.first)+outputWindow {
		id := v.list.clicks[index-v.first]
		node, _ := world.HTMLNode(m.surface, id)
		if r, ok := node.Bounds(); ok {
			v.anchor, v.anchorY = id, r.Y+scroll.Position.Y()
		}
	}
	v.first, v.dirty = first, true
	m.refreshRegion(world, pencodeRefreshOutput)
}

func (m *workspaceModel) bindOutput(world *module.Content) bool {
	v := &m.bottom.logs
	if m.bottom.active != pencodePanelOutput || v.raw || !v.bind {
		return false
	}
	v.bind = false
	if v.click == nil {
		v.click = m.outputRowClick
	}
	for _, id := range v.list.clicks {
		if node, ok := world.HTMLNode(m.surface, id); ok {
			node.OnClick(v.click)
		}
	}
	area := tabScrollArea(world, m.surface, "output-list")
	if v.tail || v.anchor != "" {
		if scroll := world.Mut[scene.UIScroll](area); scroll != nil {
			position := scroll.Position
			if !v.tail {
				node, _ := world.HTMLNode(m.surface, v.anchor)
				if bounds, ok := node.Bounds(); ok {
					position[1] = v.anchorY - bounds.Y
				}
			}
			restoreTabScroll(scroll, position, v.tail)
		}
		v.tail, v.anchor = false, ""
	}
	return true
}
