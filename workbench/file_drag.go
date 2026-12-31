package workbench

import (
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	htmlui "github.com/onix-engine/onix/ui/html"
)

type pencodeFileDrag struct {
	expandAt              time.Time
	source, target        *pencodeProject
	path, directory       string
	paths                 []string
	depth                 int
	previewX, previewY    float32
	x, y                  float32
	active, suppressClick bool
	positioned            bool
	multiple              bool
}

func (drag *pencodeFileDrag) isTarget(project *pencodeProject, directory string) bool {
	return drag.active && drag.target == project && drag.directory == directory
}

func (model *workspaceModel) renderFileDrag(view *htmlui.View) {
	drag := &model.fileDrag
	setPanelVisible(view, "file-drag-preview", drag.active)
	if !drag.active {
		return
	}
	// External drags already carry the system's file thumbnail.
	setPanelVisible(view, "file-drag-name", drag.source != nil)
	if drag.source != nil {
		name := path.Base(drag.paths[0])
		if len(drag.paths) > 1 {
			name = fmt.Sprintf(model.tr("已选择 %d 项"), len(drag.paths))
		}
		view.Text("file-drag-name", name)
	}
	setPanelVisible(view, "file-drag-target", drag.target != nil)
	if drag.target != nil {
		directory := drag.directory
		if directory == "" {
			directory = drag.target.Name
		}
		// Let the ancestors shrink before the destination folder.
		i := strings.LastIndexByte(directory, '/') + 1
		view.Attr("file-drag-icon", "src", model.themedIcon("icons/folder-opened.svg", "icon.foreground"))
		view.Text("file-drag-parent", directory[:i])
		view.Text("file-drag-directory", directory[i:])
	}
}

func (model *workspaceModel) syncFileDragPreview(world *module.Content) {
	drag := &model.fileDrag
	if !drag.active {
		return
	}
	preview, found := world.HTMLNode(model.surface, "file-drag-preview")
	root, rootFound := world.HTMLNode(model.surface, "pencode-root")
	if !found || !rootFound {
		return
	}
	size, measured := preview.Bounds()
	viewport, _ := root.Bounds()
	if !measured {
		return
	}
	x := max(4, min(drag.x+12, viewport.Width-size.Width-4))
	y := drag.y + 16
	if drag.source == nil {
		y += 12
	}
	if y+size.Height > viewport.Height-4 {
		y = drag.y - size.Height - 8
	}
	y = max(4, y)
	if !drag.positioned || drag.previewX != x || drag.previewY != y {
		drag.previewX, drag.previewY, drag.positioned = x, y, true
		world.HTMLSetOffset(model.surface, "file-drag-preview", x, y)
	}
}

func (model *workspaceModel) fileDragEnabled() bool {
	return model.screen == pencodeWorkspace && !model.sidebarHidden() && !model.folderSearch.open &&
		!model.settingsOpen && !model.quickOpen && !model.fileContext.open && model.fileContext.dialog == "" &&
		model.closing.action == pencodeCloseNone && (model.market == nil || !model.market.open)
}

func (model *workspaceModel) fileDropTarget(world *module.Content, x, y float32) (*pencodeProject, string, int) {
	if !model.pointerInsideRefs(world, x, y, []string{"sidebar"}) {
		return nil, "", 0
	}
	project, relative, isDir, depth := model.fileTreeTarget(world, x, y)
	if project != nil && !isDir {
		relative = path.Dir(relative)
		if relative == "." {
			return project, "", 0
		}
		depth--
	}
	return project, relative, depth
}

func (model *workspaceModel) setFileDragTarget(target *pencodeProject, directory string, depth int) bool {
	drag := &model.fileDrag
	if drag.target == target && drag.directory == directory {
		return false
	}
	drag.target, drag.directory, drag.depth = target, directory, depth
	drag.expandAt = time.Time{}
	if target != nil && directory != "" && !model.isProjectDirectoryExpanded(target, directory, depth) {
		drag.expandAt = time.Now().Add(650 * time.Millisecond)
		if model.app != nil && model.app.WakeAt != nil {
			model.app.WakeAt(drag.expandAt)
		}
	}
	return true
}

func (model *workspaceModel) expandFileDragTarget() bool {
	drag := &model.fileDrag
	if drag.expandAt.IsZero() || time.Now().Before(drag.expandAt) {
		return false
	}
	drag.expandAt = time.Time{}
	if !model.isProjectDirectoryExpanded(drag.target, drag.directory, drag.depth) {
		model.toggleProjectDirectory(drag.target, drag.directory, drag.depth)
	}
	return true
}

func (model *workspaceModel) updateFileDrag(world *module.Content, state *input.State) bool {
	drag := &model.fileDrag
	if state.PointerPressed() || model.uiKey(state, input.KeyEnter) || model.uiKey(state, input.KeySpace) {
		drag.suppressClick = false
	}
	if model.drawer.narrow && state.Pointer().Device == input.PointerDeviceTouch || !model.fileDragEnabled() || model.uiKey(state, input.KeyEscape) || state.MousePressed(input.MouseRight) {
		active := drag.active
		*drag = pencodeFileDrag{suppressClick: drag.suppressClick}
		return active
	}
	pointer := state.Pointer()
	zoom := max(float32(model.settings.Zoom)/100, .01)
	x, y := pointer.X/zoom, pointer.Y/zoom
	if state.PointerPressed() {
		*drag = pencodeFileDrag{}
		toggle, extend := treeSelectionModifiers(state)
		if toggle || extend {
			return false
		}
		// Use the press origin so a move coalesced into the same input frame
		// cannot turn the destination into the source.
		px, py := pointer.PressX/zoom, pointer.PressY/zoom
		if model.pointerInsideRefs(world, px, py, []string{"sidebar"}) {
			project, relative, _, _ := model.fileTreeTarget(world, px, py)
			if project != nil && relative != "" {
				drag.source, drag.path, drag.x, drag.y = project, relative, px, py
			}
		}
	}
	if drag.source == nil {
		return model.expandFileDragTarget()
	}
	if model.projectIndex(drag.source.Path) < 0 || !pointer.Down && !pointer.Released {
		active := drag.active
		*drag = pencodeFileDrag{suppressClick: drag.suppressClick}
		return active
	}
	dx, dy := x-drag.x, y-drag.y
	if !drag.active && dx*dx+dy*dy < 36 {
		if pointer.Released {
			*drag = pencodeFileDrag{}
		}
		return false
	}
	changed := !drag.active
	if changed {
		drag.multiple = drag.source.tree.selection.multiple(drag.path)
		drag.paths = drag.source.tree.selection.targets(drag.path, true)
	}
	drag.active, drag.suppressClick = true, true
	model.lastFileClick = 0
	if changed || x != drag.x || y != drag.y || pointer.Released || pointer.WheelY != 0 {
		drag.x, drag.y = x, y
		target, directory, depth := model.fileDropTarget(world, x, y)
		// The transfer also checks resolved filesystem paths at drop time.
		if target == drag.source && resourceIndex(drag.paths, directory) >= 0 {
			target, directory, depth = nil, "", 0
		}
		changed = model.setFileDragTarget(target, directory, depth) || changed
	}
	if pointer.Released {
		if drag.target != nil {
			if err := model.transferProjectResources(pencodeFileClipboard{project: drag.source, paths: drag.paths, cut: true}, drag.target, drag.directory, false); err != nil {
				model.setProjectStatus(drag.target, err.Error())
			}
			setPencodeEditorValue(world, model.surface, model.activeContent())
		} else if target, event := model.extensionFileTarget(x, y, false); target != nil {
			target.attachProjectFiles(event, drag.source, drag.paths)
		}
		*drag = pencodeFileDrag{suppressClick: true}
		return true
	}
	return model.expandFileDragTarget() || changed
}
