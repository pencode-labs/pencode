package workbench

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
)

// Paths are sorted and immutable during a scan. File-menu selections are
// project-relative. Git picker selections are relative to the repository.
type graphScope struct {
	group                 string // fixed file from a Source Control tree
	paths                 []string
	fromFiles, only, full bool
}

func (s graphScope) contains(name string) bool {
	_, ok := slices.BinarySearch(s.paths, name)
	return ok
}

// Preserve the sorted Git records for files reached later through the LSP.
// Apply the same comparison to the selection and its callers.
func (b *graphScan) change(name string) sourceFile {
	i, ok := slices.BinarySearchFunc(b.files, name, compareSourceFilePath)
	if !ok {
		return sourceFile{}
	}
	f := b.files[i]
	switch b.scope.group {
	case "staged":
		if f.Conflict || f.Index == ' ' || f.Index == '?' {
			return sourceFile{}
		}
		f.Work = ' '
	case "changes":
		if f.Conflict || f.Work == ' ' {
			return sourceFile{}
		}
		// The unstaged comparison starts at the index, even after a rename.
		if f.Index != '?' {
			f.Index, f.Previous = ' ', ""
		}
	case "merge":
		if !f.Conflict {
			return sourceFile{}
		}
	}
	return f
}

// Discover the paths before reading blobs, computing diffs or starting LSP.
// Never replace a vanished selection with unrelated files on refresh.
func (b *graphScan) selectChanges() {
	options := make([]string, len(b.files))
	selected := 0
	for i, file := range b.files {
		options[i] = file.Path
		if selected < len(b.scope.paths) && b.scope.paths[selected] == file.Path {
			selected++
		}
	}
	b.delta.options = options
	if len(options) == 1 && len(b.scope.paths) == 0 {
		b.scope.paths = options
		return
	}
	b.delta.choose = selected == 0 || selected != len(b.scope.paths)
}

type graphPickEntry struct {
	treeEntry
	file int // Index in the path-sorted options, independent of tree order.
}

type graphPickLabel struct {
	id, style string
}

type graphPicker struct {
	labels                                 map[int]graphPickLabel
	collapsed                              map[int]bool
	entries                                []graphPickEntry
	rows                                   []int
	title, locale, height, listHeight, top string
	selected                               []bool
	window                                 sourceRowRange
	count, anchor                          int
	y, viewport                            float32
	only, closeTab                         bool
}

func (s *pencodeSourceControl) graphDialog() *sourceTab {
	if strings.HasPrefix(s.Active, "code-graph") {
		if tab := s.activeTab(); tab != nil && tab.graph != nil && tab.graph.picker != nil {
			return tab
		}
	}
	return nil
}

func (g *codeGraph) chooseFiles(closeTab bool) {
	p := &graphPicker{anchor: -1, selected: make([]bool, len(g.options)), only: g.scope.only, closeTab: closeTab}
	for _, name := range g.scope.paths {
		if i, ok := slices.BinarySearch(g.options, name); ok {
			p.selected[i] = true
			p.count++
		}
	}
	// Options are sorted by path, so every directory prefix is contiguous.
	p.entries = make([]graphPickEntry, 0, len(g.options))
	previous := ""
	for file, name := range g.options {
		var depth uint16
		for i := range len(name) {
			if name[i] != '/' {
				continue
			}
			if !strings.HasPrefix(previous, name[:i+1]) {
				p.entries = append(p.entries, graphPickEntry{treeEntry: treeEntry{Path: name[:i], Depth: depth, IsDir: true}})
			}
			depth++
		}
		p.entries = append(p.entries, graphPickEntry{treeEntry: treeEntry{Path: name, Depth: depth}, file: file})
		previous = name
	}
	slices.SortFunc(p.entries, func(a, b graphPickEntry) int {
		return compareTreeEntries(a.treeEntry, b.treeEntry)
	})
	p.labels = make(map[int]graphPickLabel)
	p.collapsed = make(map[int]bool)
	p.viewport = 420
	p.rebuild()
	// Folding a directory must not move the dialog or its footer.
	p.listHeight = p.height
	g.picker = p
}

func (p *graphPicker) rebuild() {
	p.rows = p.rows[:0]
	for i := 0; i < len(p.entries); {
		p.rows = append(p.rows, i)
		row := p.entries[i]
		fold := row.IsDir && p.collapsed[i]
		i++
		for fold && i < len(p.entries) && p.entries[i].Depth > row.Depth {
			i++
		}
	}
	p.height = paneSizeStyle(p.height, "height:", len(p.rows)*pencodeTreeRowHeight, "px")
	p.setWindow(p.y, p.viewport)
}

func (p *graphPicker) setWindow(y, height float32) bool {
	p.y, p.viewport = max(y, min(0, height-float32(len(p.rows)*pencodeTreeRowHeight))), height
	first := min(len(p.rows), max(0, int(-p.y)/pencodeTreeRowHeight-4)/4*4)
	window := sourceRowRange{First: first, End: min(len(p.rows), first+int(height)/pencodeTreeRowHeight+12)}
	if p.window == window {
		return false
	}
	p.window = window
	p.top = paneSizeStyle(p.top, "top:", first*pencodeTreeRowHeight, "px")
	return true
}

func (p *graphPicker) syncScroll(m *workspaceModel, world *module.Content) bool {
	node, ok := world.HTMLNode(m.surface, "cg-list")
	if !ok {
		return false
	}
	area, ok := node.ScrollContainer()
	if !ok {
		return false
	}
	scroll := world.Ref[scene.UIScroll](area)
	return scroll != nil && p.setWindow(scroll.Position.Y(), scroll.ViewportSize.Y())
}

func (p *graphPicker) action(m *workspaceModel, tab *sourceTab, action string) {
	g := tab.graph
	switch action {
	case "cancel", "dismiss":
		g.picker = nil
		if p.closeTab {
			m.closeSourceTab(tab.Key, false)
		}
	case "picker-only":
		p.only = !p.only
	case "apply":
		if p.count == 0 {
			return
		}
		paths := make([]string, 0, p.count)
		for i, selected := range p.selected {
			if selected {
				paths = append(paths, g.options[i])
			}
		}
		g.scope.paths, g.scope.only = paths, p.only
		m.startCodeGraph(tab)
	default:
		kind, value, _ := strings.Cut(action, ":")
		i, err := strconv.Atoi(value)
		if err != nil || i < 0 {
			return
		}
		if kind == "folder" && i < len(p.entries) && p.entries[i].IsDir {
			p.collapsed[i] = !p.collapsed[i]
			p.rebuild()
			return
		}
		if kind != "pick" || i >= len(p.selected) {
			return
		}
		var extend bool
		if m.fontResources != nil {
			if state, ok := m.fontResources.Resource[*input.State](); ok {
				_, extend = treeSelectionModifiers(state)
			}
		}
		p.pick(g.options, i, extend)
	}
}

// Resolve both ends against the unfolded tree, including rows outside the viewport.
func (p *graphPicker) row(path string) (int, bool) {
	return slices.BinarySearchFunc(p.rows, treeEntry{Path: path}, func(index int, target treeEntry) int {
		return compareTreeEntries(p.entries[index].treeEntry, target)
	})
}

func (p *graphPicker) pick(options []string, file int, extend bool) {
	p.title = ""
	if extend && p.anchor >= 0 {
		a, visible := p.row(options[p.anchor])
		b, found := p.row(options[file])
		if visible && found {
			for _, index := range p.rows[min(a, b) : max(a, b)+1] {
				entry := p.entries[index]
				if !entry.IsDir && !p.selected[entry.file] {
					p.selected[entry.file] = true
					p.count++
				}
			}
			return
		}
	}
	p.anchor = file
	p.selected[file] = !p.selected[file]
	if p.selected[file] {
		p.count++
	} else {
		p.count--
	}
}

func graphToggle(b *sourceVNodeView, id, label string, active bool) {
	b.button(id, label, "class", "cg-toggle", "aria-pressed", strconv.FormatBool(active), "title", label)
}

func (g *codeGraph) renderPicker(m *workspaceModel, b *sourceVNodeView) {
	p := g.picker
	if p.title == "" || p.locale != m.locale.ID {
		p.locale = m.locale.ID
		p.title = fmt.Sprintf(m.tr("选择变更文件（已选 %d / %d）"), p.count, len(g.options))
	}
	b.open("div", "graph-backdrop", "class", "sc-backdrop pencode-close-overlay")
	b.open("section", "picker", "id", "cg-picker", "class", "pencode-close-dialog cg-picker", "role", "dialog", "aria-modal", "true", "aria-labelledby", "cg-picker-title")
	b.open("header", "heading", "class", "cg-toolbar")
	m.sourceIcon(b, "icon", "code-graph", "")
	b.text("strong", "count", p.title, "id", "cg-picker-title", "class", "cg-title")
	m.sourceIconButton(b, "cg-dismiss", m.tr("关闭"), "close", false, "")
	b.close()
	b.open("div", "list", "id", "cg-list", "class", "sc-graph", "style", p.listHeight, "tabindex", "0", "aria-label", m.tr("选择文件"))
	b.open("div", "height", "class", "sc-graph-height", "style", p.height)
	b.open("div", "window", "class", "sc-graph-window", "style", p.top)
	for _, index := range p.rows[p.window.First:p.window.End] {
		entry := p.entries[index]
		label, ok := p.labels[index]
		if !ok {
			indent := 4 + int(entry.Depth)*16
			if entry.IsDir {
				label.id = "cg-folder:" + strconv.Itoa(index)
			} else {
				indent += 20 // Align with folder icons after the disclosure arrow.
				label.id = "cg-pick:" + strconv.Itoa(entry.file)
			}
			label.style = paneSizeStyle("", "padding-left:", indent, "px")
			p.labels[index] = label
		}
		b.open("button", label.id, "id", label.id, "type", "button", "style", label.style, "title", entry.Path)
		expanded := entry.IsDir && !p.collapsed[index]
		if entry.IsDir {
			b.attr("class", "pencode-tree-row directory")
			b.attr("aria-expanded", strconv.FormatBool(expanded))
			b.text("img", "arrow", "", "src", m.themedIcon("icons/chevron-right.svg", "icon.foreground"), "class", "pencode-tree-arrow", "alt", "")
		} else {
			selected := p.selected[entry.file]
			class := "pencode-tree-row"
			if selected {
				class = "pencode-tree-row selected"
			}
			b.attr("class", class)
			b.attr("aria-pressed", strconv.FormatBool(selected))
		}
		m.sourceFileIcon(b, "icon", entry.Name(), entry.IsDir, expanded)
		b.text("span", "name", entry.Name(), "class", "pencode-tree-name")
		b.close()
	}
	b.close()
	b.close()
	b.close()
	b.open("footer", "actions", "class", "cg-picker-actions")
	graphToggle(b, "cg-picker-only", m.tr("仅显示所选文件"), p.only)
	b.button("cg-cancel", m.tr("取消"), "class", "cg-cancel")
	b.open("button", "apply", "id", "cg-apply", "type", "button", "class", "cg-apply")
	if p.count == 0 {
		b.attr("disabled", "")
	}
	b.content(m.tr("查看代码图谱"))
	b.close()
	b.close()
	b.close()
	b.close()
}
