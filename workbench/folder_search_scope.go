package workbench

import (
	"io/fs"
	"path"
	"strings"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/ui/html"
)

const folderSearchScopeRef = "folder-search-directory"

var folderSearchScopeRows = [...]string{
	"folder-search-dir-0", "folder-search-dir-1", "folder-search-dir-2",
	"folder-search-dir-3", "folder-search-dir-4", "folder-search-dir-5",
}

type folderSearchScope struct {
	value        string
	matches      [len(folderSearchScopeRows)]string
	revision     uint64
	index, count int
	show, edited bool
}

func folderSearchScopeValue(directory string) string {
	if directory == "" {
		return "."
	}
	return directory
}

func (s *folderSearchScope) match(project *pencodeProject) {
	s.revision, s.index, s.count = project.tree.revision, -1, 0
	clear(s.matches[:])
	query := path.Clean(s.value)
	if !fs.ValidPath(query) {
		return
	}
	parent, leaf := path.Split(query)
	parent = strings.TrimSuffix(parent, "/")
	if strings.HasSuffix(s.value, "/") && query != "." {
		parent, leaf = query, ""
	}
	root := query == "."
	if root {
		s.matches[0], s.count = ".", 1
	}
	var similar [len(folderSearchScopeRows)]string
	similarCount := 0
	exact := ""
	for _, entry := range project.Entries {
		if !entry.IsDir || root && entry.Depth != 0 {
			continue
		}
		dir, name := path.Split(entry.Path)
		if parent != "" && !strings.EqualFold(strings.TrimSuffix(dir, "/"), parent) {
			continue
		}
		if leaf != "" && strings.EqualFold(entry.Path, query) {
			if exact == "" || entry.Path == query {
				exact = entry.Path
			}
			continue
		}
		if root || len(name) >= len(leaf) && strings.EqualFold(name[:len(leaf)], leaf) {
			if s.count < len(s.matches) {
				s.matches[s.count] = entry.Path
				s.count++
				if root && s.count == len(s.matches) {
					break
				}
			}
		} else if similarCount < len(similar) && pencodeContainsFold(name, leaf) {
			similar[similarCount] = entry.Path
			similarCount++
		}
	}
	if exact != "" {
		s.count = min(len(s.matches), s.count+1)
		copy(s.matches[1:s.count], s.matches[:s.count-1])
		s.matches[0] = exact
	}
	s.count += copy(s.matches[s.count:], similar[:similarCount])
}

func (s *folderSearchScope) render(view *html.View) {
	view.Attr(folderSearchScopeRef, "value", s.value)
	expanded := s.show && s.count > 0
	view.Attr(folderSearchScopeRef, "aria-expanded", boolAttribute(expanded))
	if !expanded {
		view.Attr("folder-search-directories", "hidden", "")
		view.RemoveAttr(folderSearchScopeRef, "aria-activedescendant")
		return
	}
	view.RemoveAttr("folder-search-directories", "hidden")
	if s.index < 0 {
		view.RemoveAttr(folderSearchScopeRef, "aria-activedescendant")
	} else {
		view.Attr(folderSearchScopeRef, "aria-activedescendant", folderSearchScopeRows[s.index])
	}
	for i, ref := range folderSearchScopeRows {
		if i >= s.count {
			view.Attr(ref, "hidden", "")
			continue
		}
		view.RemoveAttr(ref, "hidden")
		view.Text(ref, s.matches[i])
		view.Attr(ref, "aria-selected", boolAttribute(i == s.index))
	}
}

func (m *workspaceModel) handleFolderSearchScopeEvent(world *module.Content, ref, value string, kind html.EventKind) bool {
	s := &m.folderSearch
	scope := &s.scope
	if ref == folderSearchScopeRef {
		switch kind {
		case html.EventFocus:
			if pencodeControlFocused(world, m.surface, ref) {
				scope.show = true
				scope.match(s.project)
			}
		case html.EventInput:
			scope.value, scope.show = value, true
			scope.edited = value != folderSearchScopeValue(s.directory)
			scope.match(s.project)
			m.startFolderSearch()
		case html.EventBlur:
			m.dismissFolderSearchScope(world)
		}
		return true
	}
	for i, row := range folderSearchScopeRows {
		if ref != row {
			continue
		}
		if kind == html.EventBlur {
			m.dismissFolderSearchScope(world)
		} else if scope.show && i < scope.count && m.applyFolderSearchScope(scope.matches[i]) {
			s.needsFocus = true
		}
		return true
	}
	return false
}

func (m *workspaceModel) dismissFolderSearchScope(world *module.Content) {
	focused := world.FocusedControl()
	if entity, ok := world.HTMLControl(m.surface, folderSearchScopeRef); ok && focused == entity {
		return
	}
	for _, row := range folderSearchScopeRows {
		if entity, ok := world.HTMLControl(m.surface, row); ok && focused == entity {
			return
		}
	}
	m.folderSearch.scope.show = false
}

func (m *workspaceModel) setFolderSearchScopeInput(value string) {
	m.folderSearch.scope.value = value
	if world := m.fontResources; world != nil {
		if field, ok := world.HTMLControl(m.surface, folderSearchScopeRef); ok {
			world.SetControlValue(field, value)
		}
	}
}

func (m *workspaceModel) applyFolderSearchScope(value string) bool {
	s := &m.folderSearch
	directory := path.Clean(value)
	if !fs.ValidPath(directory) || strings.IndexByte(directory, 0) >= 0 {
		s.message = m.tr("请输入项目内的目录路径")
		return false
	}
	m.setFolderSearchScopeInput(directory)
	s.scope.show, s.scope.edited = false, false
	if directory == "." {
		directory = ""
	}
	if s.directory != directory {
		s.directory, s.nextPath = directory, ""
	}
	m.startFolderSearch()
	return true
}

func (s *folderSearchScope) completionTab(state *input.State) bool {
	return s.show && s.count > 0 && state.KeyPressed(input.KeyTab) && state.KeyModifiers(input.KeyTab) == 0
}

func (m *workspaceModel) folderSearchScopeKeys(state *input.State) bool {
	s := &m.folderSearch
	scope := &s.scope
	tab := scope.completionTab(state)
	switch {
	case m.uiKey(state, input.KeyEscape) && (scope.show || scope.edited):
		scope.show = false
		if scope.edited {
			m.setFolderSearchScopeInput(folderSearchScopeValue(s.directory))
			scope.edited = false
			m.startFolderSearch()
		}
	case tab, m.uiKey(state, input.KeyEnter):
		value := scope.value
		if scope.show && scope.index >= 0 {
			value = scope.matches[scope.index]
		} else if tab {
			value = scope.matches[0]
		}
		s.needsFocus = m.applyFolderSearchScope(value)
	case m.uiKey(state, input.KeyUp), m.uiKey(state, input.KeyDown):
		if !scope.show {
			scope.show = true
			scope.match(s.project)
		}
		if scope.count > 0 {
			if m.uiKey(state, input.KeyDown) {
				scope.index = (scope.index + 1) % scope.count
			} else if scope.index <= 0 {
				scope.index = scope.count - 1
			} else {
				scope.index--
			}
		}
	default:
		return false
	}
	return true
}
