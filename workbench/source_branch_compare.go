package workbench

import (
	"errors"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
)

const sourceCompareRowHeight = 48

var sourceCompareLists = [...]string{"sc-compare-left", "sc-compare-right"}

type sourceBranchComparison struct {
	selected           *sourceCompareCommit
	key, refs, message string
	panes              [2]sourceComparePane
}

type sourceComparePane struct {
	name, ref, tip       string
	heading, height, top string
	rows                 []sourceCompareCommit
	window               sourceRowRange
	scrollY              float32
}

type sourceCompareCommit struct {
	hash, subject, meta string
	id, title           string
	incoming, merge     bool
}

func (m *workspaceModel) openBranchComparison(picker sourceBranchPicker, branch sourceBranch) {
	s := m.sourceState()
	if picker.Root != s.Snapshot.Repository.Root && !m.switchSourceRepository(picker.Root, false) {
		return
	}
	key := "compare:" + picker.Current + ":" + branch.Ref
	for _, tab := range s.Tabs {
		if tab.Key == key {
			if tab.branches.message != "" {
				tab.branches.refs = ""
			}
			m.selectEditorTab(pencodeEditorTab{source: tab})
			return
		}
	}
	c := &sourceBranchComparison{key: key, message: "Loading commits…"}
	c.panes[0] = sourceComparePane{name: picker.Current, ref: "refs/heads/" + picker.Current}
	c.panes[1] = sourceComparePane{name: branch.Name, ref: branch.Ref}
	tab := &sourceTab{Key: key, Kind: "compare", Root: picker.Root, Path: picker.Current + " ↔ " + branch.Name, branches: c}
	s.Tabs = append(s.Tabs, tab)
	m.selectEditorTab(pencodeEditorTab{source: tab})
}

// Resolve both tips in the same snapshot. Unrelated ref updates need no new log walk.
func (m *workspaceModel) updateBranchComparison(s *pencodeSourceControl, c *sourceBranchComparison) bool {
	refs := s.Snapshot.HistoryRefs
	if c.refs == refs || s.Done != nil || s.busy() || s.modal() || s.MenuOpen {
		return false
	}
	c.refs = refs
	var tips [2]string
	for line := range strings.SplitSeq(refs, "\n") {
		hash, ref, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		switch ref {
		case c.panes[0].ref:
			tips[0] = hash
		case c.panes[1].ref:
			tips[1] = hash
		default:
			continue
		}
		if tips[0] != "" && tips[1] != "" {
			break
		}
	}
	if tips[0] == c.panes[0].tip && tips[1] == c.panes[1].tip && c.message == "" {
		return false
	}
	c.selected = nil
	for i := range c.panes {
		p := &c.panes[i]
		*p = sourceComparePane{name: p.name, ref: p.ref, tip: tips[i]}
	}
	if tips[0] == "" || tips[1] == "" {
		c.message = "Branch unavailable. Refresh the repository or choose another branch."
		return true
	}
	c.message = "Loading commits…"
	r, next := s.Snapshot.Repository, *c
	m.sourceJob(sourceQuery, func() sourceResult {
		next.message = ""
		if err := r.compareBranches(&next); err != nil {
			next.message = err.Error()
		}
		return sourceResult{Compare: &next}
	})
	return true
}

func (r sourceRepository) compareBranches(c *sourceBranchComparison) error {
	// Exclude patch-equivalent commits, including ones already cherry-picked.
	data, err := r.command("log", "--left-right", "--cherry-pick", "--date-order", "--no-show-signature", "--no-notes",
		"--format=%m%H%x00%P%x00%s%x00%an%x00%as%x00", c.panes[0].tip+"..."+c.panes[1].tip, "--")
	if err != nil {
		return err
	}
	for rest := string(data); rest != ""; {
		side := 0
		switch rest[0] {
		case '>':
			side = 1
		case '<':
		default:
			return errors.New("invalid Git comparison side")
		}
		rest = rest[1:]
		var fields [5]string
		for i := range fields {
			var ok bool
			fields[i], rest, ok = strings.Cut(rest, "\x00")
			if !ok {
				return errors.New("invalid Git comparison record")
			}
		}
		rest = strings.TrimLeft(rest, "\n")
		if len(fields[0]) < 8 {
			return errors.New("invalid Git comparison hash")
		}
		p := &c.panes[side]
		p.rows = append(p.rows, sourceCompareCommit{
			hash: fields[0], subject: fields[2], meta: fields[0][:8] + " · " + fields[3] + " · " + fields[4],
			incoming: side == 1, merge: strings.Contains(fields[1], " "),
		})
	}
	for i := range c.panes {
		p := &c.panes[i]
		p.heading = "Only in " + p.name + " (" + strconv.Itoa(len(p.rows)) + ")"
		p.height = "height:" + strconv.Itoa(len(p.rows)*sourceCompareRowHeight) + "px"
		p.setWindow(sourceHistoryPageSize * sourceCompareRowHeight)
	}
	return nil
}

func (p *sourceComparePane) setWindow(height float32) bool {
	first := min(len(p.rows), max(0, int(-p.scrollY)/sourceCompareRowHeight-4)/4*4)
	window := sourceRowRange{First: first, End: min(len(p.rows), first+int(height)/sourceCompareRowHeight+12)}
	if p.window == window {
		return false
	}
	p.window = window
	p.top = paneSizeStyle(p.top, "top:", first*sourceCompareRowHeight, "px")
	return true
}

func (m *workspaceModel) syncCompareScroll(world *module.Content, c *sourceBranchComparison, restore bool) bool {
	changed := false
	for i, id := range sourceCompareLists {
		node, ok := world.HTMLNode(m.surface, id)
		if !ok {
			continue
		}
		entity, ok := node.ScrollContainer()
		if !ok {
			continue
		}
		scroll := world.Mut[scene.UIScroll](entity)
		if scroll == nil {
			continue
		}
		p := &c.panes[i]
		if restore {
			scroll.Position[1], scroll.Momentum[1] = p.scrollY, 0
		} else {
			p.scrollY = scroll.Position.Y()
		}
		changed = p.setWindow(scroll.ViewportSize.Y()) || changed
	}
	return changed
}

func (c *sourceBranchComparison) render(b *sourceVNodeView) {
	if c.message != "" {
		b.text("p", "status", c.message, "class", "muted", "role", "status")
		return
	}
	b.open("div", "compare", "class", "sc-compare")
	for side, id := range sourceCompareLists {
		p := &c.panes[side]
		b.open("section", id, "class", "sc-history sc-compare-pane", "aria-label", p.heading)
		b.text("h3", "heading", p.heading, "class", "sc-heading", "title", p.heading)
		b.open("div", "list", "id", id, "class", "sc-graph", "tabindex", "0", "aria-label", p.heading)
		if len(p.rows) == 0 {
			b.text("p", "empty", "No unique commits", "class", "muted")
		} else {
			b.open("div", "height", "class", "sc-graph-height", "style", p.height)
			b.open("div", "window", "class", "sc-graph-window", "style", p.top)
			for i := p.window.First; i < p.window.End; i++ {
				row := &p.rows[i]
				if row.id == "" {
					row.id = id + ":" + strconv.Itoa(i)
					row.title = row.hash + "\n" + row.subject + "\n" + row.meta
				}
				b.open("button", row.hash, "id", row.id, "type", "button", "class", "sc-commit sc-compare-commit", "aria-pressed", strconv.FormatBool(c.selected == row), "aria-haspopup", "menu", "title", row.title)
				b.text("span", "subject", row.subject, "class", "sc-subject")
				b.text("span", "meta", row.meta, "class", "sc-compare-meta")
				b.close()
			}
			b.close()
			b.close()
		}
		b.close()
		b.close()
	}
	b.close()
}

func (m *workspaceModel) compareContextMenu(world *module.Content, c *sourceBranchComparison, x, y float32) bool {
	for side, id := range sourceCompareLists {
		list, ok := world.HTMLNode(m.surface, id)
		if !ok {
			continue
		}
		bounds, ok := list.Bounds()
		if !ok || !languageRectContains(bounds, x, y) {
			continue
		}
		p := &c.panes[side]
		i := int(y-bounds.Y-p.scrollY) / sourceCompareRowHeight
		if i < p.window.First || i >= p.window.End {
			return false
		}
		row := &p.rows[i]
		node, ok := world.HTMLNode(m.surface, row.id)
		if !ok {
			return false
		}
		rect, ok := node.Bounds()
		rect.Y += p.scrollY
		if !ok || !languageRectContains(rect, x, y) {
			return false
		}
		c.selected = row
		root, _ := world.HTMLNode(m.surface, "pencode-root")
		area, _ := root.Bounds()
		s := m.sourceState()
		s.MenuOpen, s.BranchMenuOpen = true, false
		s.MenuPath, s.MenuHash, s.menuCompare = "", row.hash, c.key
		s.MenuX, s.MenuY = clampLanguagePopup(x-area.X, y-area.Y, area, 270, 100)
		return true
	}
	return false
}

func (c *sourceBranchComparison) pickDisabled(s *pencodeSourceControl) string {
	switch {
	case c.selected == nil || s.MenuHash != c.selected.hash || !c.selected.incoming:
		return "This commit is already on the destination branch."
	case c.selected.merge:
		return "Cherry-picking a merge commit requires selecting a mainline parent."
	case s.Snapshot.Branch != c.panes[0].name:
		return "Check out the destination branch before cherry-picking."
	case s.Snapshot.Rebasing || s.Snapshot.MergeMessage != "" || len(s.Snapshot.Groups[0]) != 0:
		return "Finish the current Git operation before cherry-picking."
	}
	return ""
}

func (c *sourceBranchComparison) selectRow(id string) {
	for side, prefix := range sourceCompareLists {
		if raw, ok := strings.CutPrefix(id, prefix+":"); ok {
			p := &c.panes[side]
			if i, err := strconv.Atoi(raw); err == nil && i >= p.window.First && i < p.window.End {
				c.selected = &p.rows[i]
			}
			return
		}
	}
}
