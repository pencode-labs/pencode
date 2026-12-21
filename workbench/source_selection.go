package workbench

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/input"
)

// Share the explorer's status read. Unstaging in a previously inactive repository
// also needs to distinguish an unborn branch from one with a HEAD.
type sourceRepositoryFiles struct {
	files   []sourceFile
	hasHead bool
}

func (s *sourceSnapshot) repositoryFiles() sourceRepositoryFiles {
	return sourceRepositoryFiles{files: s.Files, hasHead: s.HasHead}
}

type sourceTreeScope struct {
	collapsed map[string]bool
	prefix    string
	busy      bool
}

type sourceChangeSection struct {
	root, prefix   string
	added, deleted string
	collapsed      map[string]bool
	sourceRepositoryFiles
	groups   [3][]sourceFile
	trees    [3]sourceTreeCache
	windows  [3]sourceRowRange
	revision uint64
	folded   bool
}

const sourceSectionPrefix = "sc-in:"

func (m *workspaceModel) selectSourceRepositories(root string) {
	s := m.sourceState()
	if m.bottom.active != pencodePanelSourceControl || s.modal() || s.repositorySwitchBlocked() {
		return
	}
	index := slices.Index(s.Repositories, root)
	if index < 0 {
		return
	}
	var toggle, extend bool
	if m.fontResources != nil {
		if state, ok := m.fontResources.Resource[*input.State](); ok {
			toggle, extend = treeSelectionModifiers(state)
		}
	}
	current := s.Snapshot.Repository.Root
	if !toggle && !extend || current == "" {
		s.clearSourceSections()
		m.switchSourceRepository(root, false)
		m.sourceChanged()
		return
	}
	if s.selectedRepositories == nil {
		if root == current {
			return
		}
		s.selectedRepositories = map[string]*sourceChangeSection{current: nil}
		s.repositoryAnchor = current
	}
	var span sourceRowRange
	if extend {
		anchor := slices.Index(s.Repositories, s.repositoryAnchor)
		if anchor < 0 {
			anchor = index
		}
		span = sourceRowRange{First: min(anchor, index), End: max(anchor, index) + 1}
	} else if _, ok := s.selectedRepositories[root]; ok {
		delete(s.selectedRepositories, root)
	} else {
		s.repositoryAnchor = root
		s.selectedRepositories[root] = nil
	}
	s.rebuildSourceSections(m.activeProjectState(), span, toggle)
	if _, ok := s.selectedRepositories[current]; !ok && len(s.changeSections) > 0 {
		current = s.changeSections[0].root
	}
	m.switchSourceRepository(current, false)
	if len(s.changeSections) < 2 {
		s.clearSourceSections()
	}
	m.sourceChanged()
}

func (s *pencodeSourceControl) clearSourceSections() {
	if s.selectedRepositories != nil {
		s.selectedRepositories, s.changeSections, s.repositoryAnchor = nil, nil, ""
		s.cancelLineStats()
		s.syncRevision++
		s.TreeRevision++ // Folder folds may have changed while the single tree was hidden.
	}
}

// Apply a range and put all selected repositories in sidebar order in one pass.
func (s *pencodeSourceControl) rebuildSourceSections(project *pencodeProject, span sourceRowRange, additive bool) {
	clear(s.changeSections)
	s.changeSections = s.changeSections[:0]
	for i, root := range s.Repositories {
		section, selected := s.selectedRepositories[root]
		if i < span.First || i >= span.End {
			if !additive {
				delete(s.selectedRepositories, root)
				continue
			}
			if !selected {
				continue
			}
		}
		if section == nil {
			section = &sourceChangeSection{root: root, prefix: sourceSectionPrefix + url.QueryEscape(root) + ":"}
			if root == s.Snapshot.Repository.Root {
				section.sourceRepositoryFiles, section.groups = s.Snapshot.repositoryFiles(), s.Snapshot.Groups
				section.collapsed = s.Collapsed
			} else if project != nil {
				section.sourceRepositoryFiles = project.treeGit.files[root]
				section.groups = sourceFileGroups(section.files)
			}
			s.selectedRepositories[root] = section
		}
		s.changeSections = append(s.changeSections, section)
	}
	if len(s.changeSections) != len(s.selectedRepositories) {
		clear(s.selectedRepositories)
		for _, section := range s.changeSections {
			s.selectedRepositories[section.root] = section
		}
	}
	if len(s.changeSections) > 0 && s.selectedRepositories[s.repositoryAnchor] == nil {
		s.repositoryAnchor = s.changeSections[0].root
	}
	s.syncRevision++
	s.statsDirty = true
}

func (s *pencodeSourceControl) updateSourceSections(files map[string]sourceRepositoryFiles, snapshot *sourceSnapshot) {
	if snapshot != nil {
		if section := s.selectedRepositories[snapshot.Repository.Root]; section != nil {
			s.statsDirty = true
			if section.root == s.Snapshot.Repository.Root {
				snapshot = &s.Snapshot // Retain the row cache when the files are identical.
			}
			if sourceFirst(snapshot.Files) != sourceFirst(section.files) || len(snapshot.Files) != len(section.files) {
				s.changeRevision++
			}
			section.sourceRepositoryFiles, section.groups = snapshot.repositoryFiles(), snapshot.Groups
		}
	}
	if len(files) == 0 {
		return
	}
	for _, section := range s.changeSections {
		if status, ok := files[section.root]; ok {
			s.statsDirty = true
			section.hasHead = status.hasHead
			if !slices.Equal(section.files, status.files) {
				section.files, section.groups = status.files, sourceFileGroups(status.files)
				s.changeRevision++
			}
		}
	}
}

func (s *pencodeSourceControl) sectionAction(id string) (*sourceChangeSection, string) {
	if rest, ok := strings.CutPrefix(id, sourceSectionPrefix); ok {
		root, action, _ := strings.Cut(rest, ":")
		name, err := url.QueryUnescape(root)
		if err != nil || s.selectedRepositories[name] == nil {
			return nil, ""
		}
		return s.selectedRepositories[name], action
	}
	return nil, id
}

// Activate the file's owner before checking drafts or running Git. Load the
// commit graph after the file action so a refresh cannot swallow the click.
func (m *workspaceModel) activateSourceSection(section *sourceChangeSection) bool {
	s := m.sourceState()
	if section.root == s.Snapshot.Repository.Root {
		return true
	}
	if s.repositorySwitchBlocked() || s.repositoryBusy(section.root) {
		return false
	}
	s.cancelRefresh()
	click := s.lastClick
	s.selectRepository(sourceRepository{Root: section.root, Backend: m.backend, Context: s.Context})
	s.FollowPath, s.RefreshPending, s.lastClick = m.activePath, true, click
	m.sourceChanged()
	return true
}

func (m *workspaceModel) renderSourceSection(b *sourceVNodeView, section *sourceChangeSection) {
	s := m.sourceState()
	name := sourceRepositoryLabel(m.projectPath, section.root)
	current := section.root == s.Snapshot.Repository.Root
	b.open("section", section.root, "class", "sc-repository-changes")
	b.open("h2", "heading", "class", "sc-heading sc-group-heading sc-repository-heading", "data-current", strconv.FormatBool(current))
	b.open("button", "toggle", "id", section.prefix+"toggle", "type", "button", "class", "sc-group-toggle", "title", section.root, "aria-expanded", strconv.FormatBool(!section.folded), "aria-controls", section.prefix+"files")
	icon := "chevron-down"
	if section.folded {
		icon = "chevron-right"
	}
	m.sourceIcon(b, "arrow", icon, "")
	m.sourceIcon(b, "repo", "repo", "")
	b.text("span", "label", name, "class", "sc-group-label")
	added, deleted := section.added, section.deleted
	if len(section.files) == 0 {
		added, deleted = "+0", "-0"
	}
	if added != "" {
		b.text("span", "added", added, "class", "sc-line-count sc-added")
		b.text("span", "deleted", deleted, "class", "sc-line-count sc-deleted")
	}
	b.close()
	b.close()
	b.open("div", "files", "id", section.prefix+"files", "class", "sc-repository-files")
	if section.folded {
		b.attr("hidden", "")
	} else {
		scope := sourceTreeScope{prefix: section.prefix, collapsed: section.collapsed, busy: s.repositorySwitchBlocked() || s.repositoryBusy(section.root)}
		for i, group := range sourceChangeGroups {
			if len(section.groups[i]) > 0 {
				m.sourceFileTree(b, scope, group.Kind, group.Label, section.trees[i].rows, section.windows[i], 14)
			}
		}
	}
	b.close()
	b.close()
}
