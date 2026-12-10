package workbench

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

func compareSourceFilePath(file sourceFile, path string) int {
	return strings.Compare(file.Path, path)
}

func (m *workspaceModel) useSourceFolderSide(side, folder string) {
	s := m.sourceState()
	conflicts := s.Snapshot.Groups[0]
	start, _ := slices.BinarySearchFunc(conflicts, folder, compareSourceFilePath)
	end := start
	for end < len(conflicts) && strings.HasPrefix(conflicts[end].Path, folder) {
		if m.sourcePathDirty(conflicts[end].Path) {
			s.Notice = m.tr("请先保存此文件的编辑内容，再解决合并。") + "\n\n" + conflicts[end].Path
			return
		}
		end++
	}
	files := conflicts[start:end]
	if len(files) == 0 {
		return
	}
	for _, tab := range s.Tabs {
		if tab.Result != tab.Saved {
			if _, found := slices.BinarySearchFunc(files, tab.Path, compareSourceFilePath); found {
				s.Notice = m.tr("请先保存此文件的编辑内容，再解决合并。") + "\n\n" + tab.Path
				return
			}
		}
	}
	stage := byte('2')
	if side == "incoming" {
		stage = '3'
	}
	r := s.Snapshot.Repository
	m.sourceJob(sourceWrite, func() sourceResult {
		result := sourceResult{Err: r.resolveMergeFolder(folder, files, stage), Reload: true, Message: "Merge resolved and staged"}
		snapshot, err := r.snapshot(sourceHistoryPageSize)
		if err == nil {
			result.Snapshot, result.ResolvedFolder = &snapshot, folder
		} else if result.Err == nil {
			result.Err = err
		}
		return result
	})
}

type sourceMergeEntry struct {
	path, cacheInfo string
}

func (r sourceRepository) resolveMergeFolder(folder string, files []sourceFile, stage byte) error {
	if _, err := r.validatePath(folder); err != nil {
		return err
	}
	data, err := r.command("ls-files", "--unmerged", "-z", "--", folder)
	if err != nil {
		return err
	}
	// Both lists are in Git path order. Only touch paths that were checked for
	// unsaved edits and still have unmerged entries in the index.
	entries := make([]sourceMergeEntry, len(files))
	i := 0
	for record := range strings.SplitSeq(strings.TrimSuffix(string(data), "\x00"), "\x00") {
		if record == "" {
			break
		}
		header, name, ok := strings.Cut(record, "\t")
		mode, object, okMode := strings.Cut(header, " ")
		object, entryStage, okStage := strings.Cut(object, " ")
		if !ok || !okMode || !okStage || len(entryStage) != 1 {
			return errors.New("invalid Git index entry")
		}
		for i < len(files) && files[i].Path < name {
			i++
		}
		if i == len(files) {
			break
		}
		if files[i].Path != name {
			continue
		}
		if mode == "160000" {
			return fmt.Errorf("resolve the submodule conflict separately: %s", name)
		}
		entries[i].path = files[i].Path
		if entryStage[0] == stage {
			entries[i].cacheInfo = mode + "," + object + "," + name
		}
	}

	checkout := []string{"checkout-index", "--stage=" + string(stage), "--force", "--"}
	index := []string{"update-index", "--add"}
	remove := []string{"rm", "-f", "--"}
	flush := func() error {
		if len(remove) > 3 {
			if _, err := r.command(remove...); err != nil {
				return err
			}
		}
		if len(checkout) > 4 {
			if _, err := r.command(checkout...); err != nil {
				return err
			}
			// Stage the chosen Git blobs and modes, including binary files and symlinks.
			if _, err := r.command(index...); err != nil {
				return err
			}
		}
		checkout, index, remove = checkout[:4], index[:2], remove[:3]
		return nil
	}
	size := 0
	for _, entry := range entries {
		if entry.path == "" {
			continue
		}
		size += len(entry.path) + len(entry.cacheInfo) + 20
		if entry.cacheInfo == "" {
			remove = append(remove, entry.path)
		} else {
			checkout = append(checkout, entry.path)
			index = append(index, "--cacheinfo", entry.cacheInfo)
		}
		// Keep argument batches within the service and platform command-line limits.
		if size >= 8<<10 {
			if err := flush(); err != nil {
				return err
			}
			size = 0
		}
	}
	return flush()
}

func (m *workspaceModel) closeResolvedSourceTabs(s *pencodeSourceControl, folder string) {
	s.Tabs = slices.DeleteFunc(s.Tabs, func(tab *sourceTab) bool {
		if tab.Kind != "merge" || tab.Result != tab.Saved || !strings.HasPrefix(tab.Path, folder) {
			return false
		}
		if _, found := slices.BinarySearchFunc(s.Snapshot.Groups[0], tab.Path, compareSourceFilePath); found {
			return false
		}
		if m.findDiff != nil && m.findDiff.tab == tab {
			m.clearFindCache()
		}
		s.releaseTab(tab)
		if s.Active == tab.Key {
			s.Active = ""
			s.Selection++
			s.RestoreScroll = true
		}
		return true
	})
}
