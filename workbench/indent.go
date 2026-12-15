package workbench

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/text/piecetree"
	engineui "github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
)

const pencodeIndent = "    "

func (m *workspaceModel) indentEditorNewlines(state *input.State) bool {
	if state.KeyPressedDuringComposition(input.KeyEnter) {
		return false
	}
	var scratch [8]input.TextEdit
	edits := state.AppendTextEdits(scratch[:0])
	isEnter := func(edit input.TextEdit) bool {
		return !edit.DuringComposition && (edit.Command == input.TextCommandEnter || edit.Text == "\n" && state.KeyPressed(input.KeyEnter))
	}
	if !slices.ContainsFunc(edits, isEnter) {
		return false
	}
	file := m.activeFile()
	if file == nil || file.pageLoading || m.editor.file != file {
		return false
	}
	field := m.fontResources.Mut[engineui.TextField](m.editor.control)
	if field == nil || field.Buffer != &file.buffer || field.Text() != file.snapshot() {
		return false
	}
	anchor, caret := field.Anchor, field.Caret
	value := field.Text()
	var language *editorLanguageIndent
	// Apply queued typing in order so each Enter sees the line it actually splits.
	for i, edit := range edits {
		if edit.HasSelection {
			length := field.Buffer.Runes()
			anchor = min(max(edit.SelectionStart, 0), length)
			caret = min(max(edit.SelectionEnd, 0), length)
			continue
		}
		caretLimit := -1
		if isEnter(edit) {
			if language == nil {
				language = editorIndentLanguage(file.Path)
			}
			start := min(anchor, caret)
			text, end, tail := m.editor.lineBreak(language, field.Buffer, start, max(anchor, caret))
			anchor, caret = start, end
			edits[i] = input.TextEdit{Text: text}
			if tail != 0 {
				caretLimit = start + utf8.RuneCountInString(text[:len(text)-tail])
			}
		}
		value, caret, _ = field.Buffer.ApplyEdits(value, anchor, caret, field.MaxRunes, true, edits[i:i+1])
		if caretLimit >= 0 {
			caret = min(caret, caretLimit)
		}
		anchor = caret
	}
	field.Source, field.Caret, field.Anchor, field.Composition = value, caret, anchor, ""
	state.SetTextInputSelection(min(caret, anchor), max(caret, anchor))
	if m.editorInput(m.fontResources, htmlui.Event{Document: true, Snapshot: value}) && len(file.undo) != 0 {
		file.undo[len(file.undo)-1].newCaret = caret
	}
	return true
}

func editorIndentEnd(source piecetree.Snapshot, start, end int) int {
	cursor := source.Cursor(start, end)
	for cursor.Byte() == ' ' || cursor.Byte() == '\t' {
		cursor.Advance(1)
	}
	return cursor.Offset()
}

func editorLineEnd(buffer *input.TextBuffer, line int) int {
	end := buffer.Len()
	if line+1 < buffer.Lines() {
		end = buffer.LineStart(line+1) - 1
		if end > 0 && buffer.Snapshot().ByteAt(end-1) == '\r' {
			end--
		}
	}
	return end
}

func (editor *pencodeEditor) indentText(source piecetree.Snapshot, start, end int) string {
	line := source.Slice(start, end)
	if editor.brackets.source != source {
		return line
	}
	var text strings.Builder
	copied := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '{', '}', '[', ']', '(', ')':
			if !editor.brackets.codeBracket(source, start+i) {
				text.WriteString(line[copied:i])
				copied = i + 1
			}
		}
	}
	if copied == 0 {
		return line
	}
	text.WriteString(line[copied:])
	return text.String()
}

func (editor *pencodeEditor) inheritedIndent(rules *editorIndentRules, buffer *input.TextBuffer, line int, before, indent string) (string, bool) {
	source := buffer.Snapshot()
	for strings.TrimSpace(before) == "" || rules.UnIndentedLinePattern.matches(before) {
		if line == 0 {
			return indent, false
		}
		line--
		before = editor.indentText(source, buffer.LineStart(line), editorLineEnd(buffer, line))
	}
	start := buffer.LineStart(line)
	indent = source.Slice(start, editorIndentEnd(source, start, editorLineEnd(buffer, line)))
	if rules.IncreaseIndentPattern.matches(before) || rules.IndentNextLinePattern.matches(before) {
		return indent, true
	}
	if rules.DecreaseIndentPattern.matches(before) {
		return indent, false
	}
	// A single-statement body inherits the outermost temporary indentation.
	for line--; line >= 0; line-- {
		start = buffer.LineStart(line)
		end := editorLineEnd(buffer, line)
		previous := editor.indentText(source, start, end)
		if !rules.IndentNextLinePattern.matches(previous) || rules.IncreaseIndentPattern.matches(previous) || rules.DecreaseIndentPattern.matches(previous) {
			break
		}
		indent = source.Slice(start, editorIndentEnd(source, start, end))
	}
	return indent, false
}

func unshiftEditorIndent(indent string) string {
	end := len(indent)
	for end > 0 && len(indent)-end < len(pencodeIndent) && indent[end-1] == ' ' {
		end--
	}
	if end == len(indent) && end > 0 {
		end--
	}
	return indent[:end]
}

func (editor *pencodeEditor) lineBreak(language *editorLanguageIndent, buffer *input.TextBuffer, start, end int) (text string, replaceEnd, tail int) {
	startByte, endByte := buffer.ByteOffset(start), buffer.ByteOffset(end)
	line, column := buffer.Position(startByte)
	lineStart := buffer.ByteOffset(start - column)
	endLine := line
	if endByte != startByte {
		endLine, _ = buffer.Position(endByte)
	}
	source := buffer.Snapshot()
	indentEnd := editorIndentEnd(source, lineStart, startByte)
	endOfLine := max(endByte, editorLineEnd(buffer, endLine))
	originalIndent := source.Slice(lineStart, indentEnd)
	indent := originalIndent
	before := editor.indentText(source, lineStart, startByte)
	after := editor.indentText(source, endByte, endOfLine)
	var previous string
	if line > 0 && len(language.OnEnterRules) > 0 {
		previous = editor.indentText(source, buffer.LineStart(line-1), editorLineEnd(buffer, line-1))
	}
	action := language.enterAction(previous, before, after)
	if action.Indent == "" && language.IndentationRules != nil {
		rules := language.IndentationRules
		if strings.TrimSpace(before) != "" || startByte == endOfLine {
			base, increase := editor.inheritedIndent(rules, buffer, line, before, indent)
			indent = base
			if increase {
				action.Indent = "indent"
			}
			if rules.DecreaseIndentPattern.matches(after) {
				if increase {
					action.Indent = ""
				} else {
					action.Indent = "outdent"
				}
			}
		}
		// The indentation belongs to the new line after a split.
		whitespaceEnd := editorIndentEnd(source, endByte, endOfLine)
		end += whitespaceEnd - endByte
	}
	indent = indent[:max(0, len(indent)-action.RemoveText)]
	unit := pencodeIndent
	if strings.ContainsRune(indent, '\t') {
		unit = "\t"
	}
	switch action.Indent {
	case "indent":
		if startByte == endOfLine && start == end && action.AppendText == "" {
			next := buffer.LineStart(line + 1)
			nextEnd := editorLineEnd(buffer, line+1)
			body := editorIndentEnd(source, next, nextEnd)
			if body-next > len(indent) && body < nextEnd &&
				source.Slice(next, next+len(indent)) == indent {
				return source.Slice(next-1, body), end, 0
			}
		}
		return "\n" + indent + unit + action.AppendText, end, 0
	case "indentOutdent":
		appendText := action.AppendText
		if appendText == "" {
			appendText = unit
		}
		return "\n" + indent + appendText + "\n" + indent, end, len(indent) + 1
	case "outdent":
		indent = unshiftEditorIndent(indent)
	}
	if action.AppendText == "" && indent == originalIndent && lineStart > 0 {
		return source.Slice(lineStart-1, indentEnd), end, 0
	}
	return "\n" + indent + action.AppendText, end, 0
}

func (model *workspaceModel) indentEditorSelection(world *module.Content, unindent bool) bool {
	if model.activeFile() == nil || world == nil {
		return false
	}
	field, ok := world.Get[engineui.TextField](model.editor.control)
	if !ok || !field.Focused {
		return false
	}
	content := model.activeContent()
	start, end := min(field.Anchor, field.Caret), max(field.Anchor, field.Caret)
	buffer := model.activeFile().textBuffer(content)
	startByte, endByte := buffer.ByteOffset(start), buffer.ByteOffset(end)
	if !unindent && start == end {
		value := content[:startByte] + pencodeIndent + content[startByte:]
		if model.updateActiveContent(value) {
			model.setEditorValueAndCaret(world, value, field.Caret+len(pencodeIndent))
		}
		return true
	}

	lastByte := endByte
	if end > start && lastByte > 0 && content[lastByte-1] == '\n' {
		lastByte--
	}
	firstLine := strings.LastIndexByte(content[:startByte], '\n') + 1
	lastLine := strings.LastIndexByte(content[:lastByte], '\n') + 1
	anchorByte, caretByte := startByte, endByte
	if field.Anchor > field.Caret {
		anchorByte, caretByte = endByte, startByte
	}
	anchor, caret := field.Anchor, field.Caret
	var result strings.Builder
	result.Grow(len(content) + len(pencodeIndent))
	cursor := 0
	changed := false
	for line := firstLine; line <= lastLine; {
		result.WriteString(content[cursor:line])
		removed, inserted := 0, 0
		if unindent {
			if line < len(content) && content[line] == '\t' {
				removed = 1
			} else {
				for removed < len(pencodeIndent) && line+removed < len(content) && content[line+removed] == ' ' {
					removed++
				}
			}
		} else {
			result.WriteString(pencodeIndent)
			inserted = len(pencodeIndent)
		}
		changed = changed || removed != 0 || inserted != 0
		anchor += pencodeIndentPositionChange(anchorByte, line, removed, inserted)
		caret += pencodeIndentPositionChange(caretByte, line, removed, inserted)
		cursor = line + removed
		next := strings.IndexByte(content[line:], '\n')
		if next < 0 {
			break
		}
		line += next + 1
	}
	if !changed {
		return true
	}
	result.WriteString(content[cursor:])
	value := result.String()
	if model.updateActiveContent(value) {
		setPencodeEditorValue(world, model.surface, value)
		if updated := world.Mut[engineui.TextField](model.editor.control); updated != nil {
			updated.Anchor, updated.Caret = anchor, caret
		}
	}
	return true
}

func pencodeIndentPositionChange(position, line, removed, inserted int) int {
	if position >= line+removed {
		return inserted - removed
	}
	if position > line {
		return inserted - (position - line)
	}
	return 0
}

func pencodeSelectionBytes[V piecetree.Value](content V, start, end int) (int, int) {
	value := piecetree.Text(content)
	if start > end {
		start, end = end, start
	}
	left := value.ByteOffset(start)
	if start == end {
		return left, left
	}
	return left, value.ByteOffset(end)
}
