package workbench

import (
	"fmt"
	"path"
	"strconv"

	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/pencode-labs/pencode/protocol"
)

const (
	folderSearchPageSize   = 12 // files
	folderSearchRowHeight  = 28
	folderSearchWindowSize = 32 // rows, including overscan for the 360px viewport
)

func (s *pencodeFolderSearch) fileCollapsed(file int) bool {
	return s.collapsedByDefault != s.foldExceptions[file]
}

func (s *pencodeFolderSearch) allFilesCollapsed() bool {
	if s.collapsedByDefault {
		return len(s.foldExceptions) == 0
	}
	return len(s.foldExceptions) == len(s.result.Files)
}

func (s *pencodeFolderSearch) pageCount() int {
	return (len(s.result.Files) + folderSearchPageSize - 1) / folderSearchPageSize
}

func (s *pencodeFolderSearch) fileMatches(file int) []protocol.TextMatch {
	if matches := s.details.files[file%folderSearchPageSize].matches; matches != nil {
		return matches
	}
	return s.result.Files[file].Matches
}

// A header (match == -1) is selectable even when collapsed or awaiting previews.
func (s *pencodeFolderSearch) rebuildPage(selected folderSearchRow) {
	s.rows, s.index = s.rows[:0], 0
	start := s.page * folderSearchPageSize
	for file := start; file < min(start+folderSearchPageSize, len(s.result.Files)); file++ {
		header := len(s.rows)
		s.rows = append(s.rows, folderSearchRow{file, -1})
		if !s.fileCollapsed(file) {
			for match := range s.fileMatches(file) {
				s.rows = append(s.rows, folderSearchRow{file, match})
			}
		}
		if file == selected.file {
			s.index = header
			if selected.match >= 0 && selected.match < len(s.rows)-header-1 {
				s.index += 1 + selected.match
			}
		}
	}
	s.first = min(s.first, max(0, len(s.rows)-folderSearchWindowSize))
	s.dirty = true
}

func (m *workspaceModel) changeFolderSearchPage(step int) {
	s := &m.folderSearch
	pages := s.pageCount()
	if pages <= 1 {
		return
	}
	s.details.reset()
	s.page = (s.page + step + pages) % pages
	s.first = 0
	s.rebuildPage(folderSearchRow{file: s.page * folderSearchPageSize})
	s.revealResult = true
	m.loadFolderSearchPage()
}

func (m *workspaceModel) advanceFolderSearch(step int) {
	s := &m.folderSearch
	if len(s.rows) == 0 {
		return
	}
	next := s.index + step
	switch {
	case next < 0:
		m.changeFolderSearchPage(-1)
		s.index = len(s.rows) - 1
	case next >= len(s.rows):
		m.changeFolderSearchPage(1)
		s.index = 0
	default:
		s.index = next
	}
	s.dirty, s.revealResult = true, true
}

func (m *workspaceModel) renderFolderSearchPage() {
	s := &m.folderSearch
	b := &s.view
	b.reset()
	if pages := s.pageCount(); pages > 1 {
		s.pageLabel = fmt.Sprintf("%d / %d", s.page+1, pages)
	} else {
		s.pageLabel = ""
	}
	spacer := func(key string, rows int) {
		if rows > 0 {
			b.text("div", key, "", "class", "pencode-folder-spacer", "aria-hidden", "true", "style", fmt.Sprintf("height:%dpx", rows*folderSearchRowHeight))
		}
	}
	spacer("\x00before", s.first)
	end := min(s.first+folderSearchWindowSize, len(s.rows))
	for i := s.first; i < end; {
		fileIndex := s.rows[i].file
		file := &s.result.Files[fileIndex]
		b.open("div", file.Path, "class", "pencode-folder-group", "role", "group", "aria-label", file.Path)
		for ; i < end && s.rows[i].file == fileIndex; i++ {
			row := s.rows[i]
			id := "folder-search-result-" + strconv.Itoa(i)
			if row.match < 0 {
				expanded := !s.fileCollapsed(fileIndex)
				b.open("button", "header", "id", id, "class", "pencode-folder-location", "type", "button", "aria-expanded", boolAttribute(expanded), "aria-selected", boolAttribute(i == s.index), "role", "option")
				m.sourceIcon(b, "arrow", "chevron-right", "pencode-folder-arrow")
				m.sourceFileIcon(b, "icon", path.Base(file.Path), false, false)
				b.text("span", "path", file.Path, "class", "pencode-folder-path", "title", file.Path)
				detail := s.details.files[fileIndex%folderSearchPageSize]
				if expanded && detail.err != nil {
					b.text("span", "error", detail.err.Error(), "class", "pencode-folder-position")
				} else if expanded && s.details.ready != nil && len(s.fileMatches(fileIndex)) == 0 {
					b.text("span", "loading", "…")
				}
				b.close()
				continue
			}
			match := s.fileMatches(fileIndex)[row.match]
			class := "pencode-folder-result"
			if i == s.index {
				class += " active"
			}
			b.open("button", id, "id", id, "type", "button", "class", class, "role", "option", "aria-selected", boolAttribute(i == s.index))
			b.text("span", "position", fmt.Sprintf("%d:%d", match.Line, match.Column), "class", "pencode-folder-position")
			b.open("span", "preview", "class", "pencode-folder-preview")
			renderFolderSearchPreview(b, match, s.preview.tokens(i-s.first))
			b.close()
			b.close()
		}
		b.close()
	}
	spacer("\x00after", len(s.rows)-end)
	s.nodes, s.dirty = b.nodes(), false
}

func (m *workspaceModel) syncFolderSearchScroll(world *module.Content) {
	s := &m.folderSearch
	if !s.open || len(s.rows) == 0 {
		return
	}
	list, ok := world.HTMLNode(m.surface, "folder-search-results")
	if !ok {
		return
	}
	area, ok := list.ScrollContainer()
	if !ok {
		return
	}
	scroll := world.Mut[scene.UIScroll](area)
	if scroll == nil || scroll.ViewportSize[1] <= 0 {
		return
	}
	top := -scroll.Position[1]
	if s.revealResult {
		rowTop := float32(s.index * folderSearchRowHeight)
		top = min(top, rowTop)
		top = max(0, max(top, rowTop+folderSearchRowHeight-scroll.ViewportSize[1]))
		if s.index <= 1 {
			top = 0
		}
		scroll.Position[1], scroll.Momentum[1] = -top, 0
		s.revealResult = false
	}
	first := min(max(0, int(top)/folderSearchRowHeight-8)/8*8, max(0, len(s.rows)-folderSearchWindowSize))
	if first != s.first {
		s.first, s.dirty = first, true
		m.refreshRegion(world, pencodeRefreshFolderSearch)
	}
}
