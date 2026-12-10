package workbench

import (
	"strings"

	"github.com/onix-engine/onix/scene"
)

type sourceConflict struct {
	Local, Incoming string
	Start, End, Row int
}

type sourceMergeSelection struct {
	value, gutterTop           string
	conflicts                  []sourceConflict
	layout                     scene.TextLineLayout2D
	index, caret               int
	gutterWindow               sourceRowRange
	lines                      int
	firstOffset                [1]float32
	resultScroll               [2]float32
	sourceAnchor, resultAnchor float32
	gutterOffset               float32
	reveal, markers            bool
}

// Byte offsets preserve CRLF, trailing newlines and all text outside a conflict.
func (t *sourceTab) mergeSelection() *sourceMergeSelection {
	if t.merge == nil {
		t.merge = &sourceMergeSelection{reveal: true}
	}
	m := t.merge
	if m.value == t.Result {
		return m
	}
	value := t.Result
	m.value, m.markers = value, false
	clear(m.conflicts)
	conflicts := m.conflicts[:0]
	start, local, base, incoming, offset := -1, -1, -1, -1, 0
	row, startRow := 0, 0
	for line := range strings.SplitAfterSeq(value, "\n") {
		text := strings.TrimRight(line, "\r\n")
		if !m.markers {
			m.markers = sourceMarkerLine(text)
		}
		switch {
		case (text == "<<<<<<<" || strings.HasPrefix(text, "<<<<<<< ")) && start < 0:
			startRow = row
			start, local, base, incoming = offset, offset+len(line), -1, -1
		case (text == "|||||||" || strings.HasPrefix(text, "||||||| ")) && start >= 0 && incoming < 0:
			base = offset
		case text == "=======" && start >= 0 && incoming < 0:
			if base < 0 {
				base = offset
			}
			incoming = offset + len(line)
		case (text == ">>>>>>>" || strings.HasPrefix(text, ">>>>>>> ")) && start >= 0 && incoming >= 0:
			conflicts = append(conflicts, sourceConflict{Start: start, End: offset + len(line), Row: startRow, Local: value[local:base], Incoming: value[incoming:offset]})
			start = -1
		}
		offset += len(line)
		row++
	}
	m.lines = row
	if value == "" || strings.HasSuffix(value, "\n") {
		m.lines++
	}
	m.conflicts = conflicts
	m.index = min(m.index, max(0, len(conflicts)-1))
	return m
}

func (t *sourceTab) resolveConflict(side string) {
	m := t.mergeSelection()
	if len(m.conflicts) == 0 {
		return
	}
	c := m.conflicts[m.index]
	var replacement string
	switch side {
	case "local":
		replacement = c.Local
	case "incoming":
		replacement = c.Incoming
	case "both":
		replacement = c.Local + c.Incoming
	default:
		return
	}
	t.editResult(t.Result[:c.Start] + replacement + t.Result[c.End:])
	m.reveal = true
}

// Navigate the aligned inputs when a conflict side has an unambiguous line range.
func (t *sourceTab) conflictRow(c sourceConflict) int {
	for side, snippet := range [...]string{c.Local, c.Incoming} {
		if snippet == "" {
			continue
		}
		text := t.Local
		if side == 1 {
			text = t.Incoming
		}
		before, after, found := strings.Cut(text, snippet)
		if !found || before != "" && before[len(before)-1] != '\n' || strings.Contains(after, snippet) {
			continue
		}
		line := 1 + strings.Count(before, "\n")
		for i, row := range t.Rows {
			if side == 0 && row.LeftNumber == line || side == 1 && row.RightNumber == line {
				return i
			}
		}
	}
	return -1
}

// Comparison and ordinary files share delta history and the same memory budget.
func (t *sourceTab) editResult(value string) {
	if value == t.Result {
		return
	}
	t.Preview = false
	start, oldEnd, newEnd, _, changed := t.buffer.ChangedRange(t.Result, value)
	if !changed {
		start, oldEnd, newEnd, _ = pencodeChangedRange(t.Result, value)
	}
	t.recordEdit(pencodeEdit{start: start, removed: t.Result[start:oldEnd], inserted: value[start:newEnd]})
	t.replaceContent(t.Result, value, start, oldEnd, newEnd)
	t.Result = value
}
func (t *sourceTab) undoResult(redo bool) bool {
	value, _, ok := t.restoreEdit(t.Result, redo)
	if ok {
		t.Preview = false
		t.Result = value
	}
	return ok
}
