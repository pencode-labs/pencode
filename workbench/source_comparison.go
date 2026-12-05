package workbench

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

type sourceComparison struct {
	document *pencodeCustomDocument
	root     string
	input    string
}

func (m *workspaceModel) comparisonProvider(name string) *extensions.Editor {
	var best *extensions.Editor
	score := 0
	for _, editor := range m.customEditors {
		if editor.Location != peb.CompareWith || editor.Disabled || editor.Hidden {
			continue
		}
		match := editorMatch(&editor.Action, filepath.Base(name))
		if match > score || match != 0 && match == score && editor.Default && !best.Default {
			score, best = match, editor
		}
	}
	return best
}

func (r sourceRepository) comparisonInput(file sourceFile, kind, revision, oldPath string) (*sourceComparison, error) {
	input := peb.ComparisonInput{Root: r.Root}
	left, right := &input.Left, &input.Right
	var leftSpec, rightSpec string
	switch kind {
	case "staged", "history":
		base, next := "HEAD", ""
		left.Label, right.Label = "HEAD", "暂存区"
		if kind == "history" {
			base, next = revision+"^", revision
			left.Label, right.Label = "父提交", revision[:min(8, len(revision))]
		}
		if file.Index != 'A' {
			leftSpec = base + ":" + oldPath
		}
		if file.Index != 'D' {
			rightSpec = next + ":" + file.Path
		}
	case "changes":
		left.Label, right.Label = "暂存区", "工作区"
		if file.Index != '?' && file.Work != 'A' {
			name := file.Path
			if file.Work == 'R' || file.Work == 'C' {
				name = oldPath
			}
			leftSpec = ":" + name
		}
		if file.Work != 'D' {
			right.Path = file.Path
		}
	}
	sides := [2]*peb.ComparisonSide{left, right}
	for i, spec := range [...]string{leftSpec, rightSpec} {
		if spec == "" {
			continue
		}
		id, err := r.command("rev-parse", "--verify", "--end-of-options", spec)
		if err != nil {
			return nil, err
		}
		sides[i].Blob = strings.TrimSpace(string(id))
	}
	data, err := json.Marshal(input)
	return &sourceComparison{root: r.Root, input: string(data)}, err
}

func (c *sourceComparison) close() {
	if d := c.document; d != nil {
		delete(d.model.customDocuments, d.file)
		d.close()
	}
}
