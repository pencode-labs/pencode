package workbench

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/onix-engine/onix/window"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/output"
)

type pencodeMarketOperation uint8

const (
	pencodeMarketRefresh pencodeMarketOperation = iota
	pencodeMarketInstall
	pencodeMarketDownload
	pencodeMarketUpdate
	pencodeMarketUpdateAll
	pencodeMarketUninstall
	pencodeMarketEnable
	pencodeMarketDisable
	pencodeMarketOpenDirectory
	pencodeMarketRead
)

func (op pencodeMarketOperation) installsPackage() bool {
	return op == pencodeMarketInstall || op == pencodeMarketDownload || op == pencodeMarketUpdate
}

type pencodeMarketTab uint8

const (
	marketAll pencodeMarketTab = iota
	marketInstalled
	marketUninstalled
	marketUpdates
)

var marketTabRefs = [...]string{
	marketAll: "market-all", marketInstalled: "market-installed",
	marketUninstalled: "market-uninstalled", marketUpdates: "market-updates",
}

type pencodeMarketResult struct {
	owner     *pencodeProject
	err       error
	bundles   map[string]*extensions.Bundle
	logos     marketLogos
	catalog   pencodeMarketCatalog
	platform  [2]string
	directory string
	id        string
	selected  string // Selection when the task started.
	items     []extensions.Installed
	op        pencodeMarketOperation
}

type pencodeMarketTask struct {
	cancel            context.CancelFunc
	done              chan struct{}
	status            string
	updates           []*extensions.Listing
	result            pencodeMarketResult
	completed, failed int
}

type pencodeMarketplaceView struct {
	filter, selected, feedback, menuID string
	menuStyle                          string
	tab                                pencodeMarketTab
	open                               bool
	confirming                         bool
}

// Catalog updates and installations continue when the foreground project changes.
type pencodeMarketplace struct {
	project                      *pencodeProject
	rowsModel                    *workspaceModel
	installedByID                map[string]marketInstalledRow
	installedLogos, catalogLogos marketLogos
	rowsTheme                    *pencodeTheme
	rowsLocale                   string
	selectedLogo                 string
	counts                       [len(marketTabRefs)]string
	selectedItem                 *extensions.Installed
	selectedListing              *extensions.Listing
	catalogTask                  *pencodeMarketCatalogTask
	catalogError                 error
	source                       extensions.Marketplace
	catalogDue                   time.Time
	cacheDirectory               string
	platform                     [2]string
	listings                     []extensions.Listing
	updates                      []*extensions.Listing
	pending                      map[string]*pencodeMarketTask // Empty ID reserves a catalog-wide operation.
	details                      [5]string
	pencodeMarketplaceView
	directory              string // Backend path; only local workspaces can open it.
	items                  []extensions.Installed
	rows                   []pencodeMarketProps
	revision, rowsRevision uint64
	catalogStarted         bool
	download               bool
}

type marketInstalledRow struct {
	item  *extensions.Installed
	index int
}

type pencodeMarketProps struct {
	Model                   *workspaceModel
	ID, Name, Description   string
	Logo, State, StateLabel string
	Selected, Busy          bool
}

func (m *pencodeMarketplace) stop() {
	if m == nil {
		return
	}
	if task := m.catalogTask; task != nil {
		task.cancel()
		<-task.done
		m.catalogTask = nil
	}
	for _, task := range m.pending {
		task.cancel()
	}
	for id, task := range m.pending {
		<-task.done
		for _, bundle := range task.result.bundles {
			bundle.Close()
		}
		delete(m.pending, id)
	}
	m.items, m.listings, m.directory = nil, nil, ""
	m.installedLogos, m.catalogLogos = nil, nil
	m.platform, m.catalogDue, m.catalogError = [2]string{}, time.Time{}, nil
	m.revision++
}

func (model *workspaceModel) backgroundWake() func() {
	if model.app == nil {
		return nil
	}
	if wake := model.app.WakeAt; wake != nil {
		return func() { wake(time.Now()) }
	}
	return model.app.RequestRender
}

func (model *workspaceModel) startMarketOperation(op pencodeMarketOperation, source, id string) {
	m := model.market
	if m == nil || m.pending[""] != nil {
		return
	}
	if (op == pencodeMarketRefresh || op == pencodeMarketUpdateAll) && m.catalogTask != nil {
		return
	}
	if op == pencodeMarketOpenDirectory && (model.remoteWorkspace() || m.directory == "") {
		return
	}
	if model.session == nil || model.session.backend == nil {
		m.feedback = model.tr("服务未连接")
		return
	}
	if op == pencodeMarketDownload || op == pencodeMarketUpdate {
		if !m.download || m.selectedListing.Name != id {
			return
		}
	}
	if op == pencodeMarketInstall {
		var err error
		id, err = extensions.LocalPackageID(source)
		if err != nil {
			m.feedback = fmt.Sprintf(model.tr("选择扩展失败：%v"), err)
			model.logOutput(extensions.MarketplaceOutputChannelName, "[ERROR] "+m.feedback)
			return
		}
	}
	if m.pending[id] != nil || id == "" && len(m.pending) != 0 {
		return
	}
	task := &pencodeMarketTask{result: pencodeMarketResult{owner: model.activeProjectState(), selected: m.selected}}
	if op == pencodeMarketUpdateAll {
		if len(m.updates) == 0 || m.rowsRevision != m.revision {
			return
		}
		// Keep the original targets even when the user changes tabs or projects.
		task.updates = slices.Clone(m.updates)
	}
	if m.pending == nil {
		m.pending = make(map[string]*pencodeMarketTask)
	}
	m.pending[id] = task
	model.runMarketTask(task, op, source, id)
}

func (model *workspaceModel) marketView(owner *pencodeProject) *pencodeMarketplaceView {
	m := model.market
	if owner != m.project {
		return &model.storedView(owner).market
	}
	return &m.pencodeMarketplaceView
}

func (model *workspaceModel) runMarketTask(task *pencodeMarketTask, op pencodeMarketOperation, source, id string) {
	m := model.market
	owner := task.result.owner
	var listing extensions.Listing
	if op == pencodeMarketUpdateAll {
		listing = *task.updates[task.completed]
		op, id = pencodeMarketUpdate, listing.Name
	} else if op == pencodeMarketDownload || op == pencodeMarketUpdate {
		listing = *m.selectedListing
	}
	status := model.tr("正在读取扩展…")
	switch op {
	case pencodeMarketInstall, pencodeMarketDownload:
		status = model.tr("正在安装扩展…")
	case pencodeMarketUpdate:
		status = model.tr("正在更新扩展…")
	case pencodeMarketUninstall:
		status = model.tr("正在卸载扩展…")
	case pencodeMarketEnable:
		status = model.tr("正在启用扩展…")
	case pencodeMarketDisable:
		status = model.tr("正在禁用扩展…")
	case pencodeMarketOpenDirectory:
		status = model.tr("正在打开扩展目录…")
		source = m.directory
	}
	model.marketView(owner).feedback = ""
	message := status
	if id != "" {
		message = id + " · " + status
	}
	if len(task.updates) != 0 {
		message = fmt.Sprintf("%d/%d · %s", task.completed+1, len(task.updates), message)
	}
	model.logProjectOutput(owner, extensions.MarketplaceOutputChannelName, "[INFO] "+message)
	ctx, cancel := context.WithCancel(output.WithStore(context.Background(), model.projectOutput(owner)))
	task.cancel, task.done, task.status = cancel, make(chan struct{}), status
	backend, wake := model.session.backend, model.backgroundWake()
	var known map[string]bool
	if op == pencodeMarketRead || op == pencodeMarketRefresh {
		known = make(map[string]bool, len(model.extensionStates))
		for id, state := range model.extensionStates {
			known[id] = state == pencodeExtensionLoaded
		}
	}
	marketSource := m.source
	platform, cacheDirectory := m.platform, m.cacheDirectory
	task.result = pencodeMarketResult{owner: owner, op: op, id: id, selected: task.result.selected}
	go func() {
		if wake != nil {
			defer wake()
		}
		defer close(task.done)
		r := &task.result
		switch op {
		case pencodeMarketInstall, pencodeMarketDownload, pencodeMarketUpdate:
			var item extensions.Installed
			var bundle *extensions.Bundle
			if op == pencodeMarketInstall {
				item, bundle, r.err = extensions.Install(ctx, backend, source)
			} else {
				item, bundle, r.err = marketSource.Install(ctx, backend, listing, op == pencodeMarketUpdate)
			}
			if r.err == nil {
				r.id, r.items = item.ID, []extensions.Installed{item}
				r.logos.add(item.ID, item.IconSVG)
				r.bundles = map[string]*extensions.Bundle{item.ID: bundle}
			}
		case pencodeMarketUninstall:
			r.err = backend.RemoveExtension(ctx, id)
		case pencodeMarketEnable, pencodeMarketDisable:
			var bundle *extensions.Bundle
			var item extensions.Installed
			item, bundle, r.err = extensions.SetEnabled(ctx, backend, id, op == pencodeMarketEnable)
			if r.err == nil {
				r.items = []extensions.Installed{item}
				r.logos.add(item.ID, item.IconSVG)
				r.bundles = map[string]*extensions.Bundle{id: bundle}
			}
		case pencodeMarketOpenDirectory:
			openCtx, stop := context.WithTimeout(ctx, 5*time.Second)
			r.err = openExternalCommand(openCtx, source).Run()
			stop()
		case pencodeMarketRead, pencodeMarketRefresh:
			catalog, err := backend.ListExtensions(ctx)
			r.err = err
			r.items, r.directory = catalog.Items, catalog.Directory
			if r.err == nil {
				r.platform = [2]string{catalog.OS, catalog.Arch}
				if platform != r.platform {
					r.catalog = readMarketCatalog(marketCatalogPath(cacheDirectory, marketSource, r.platform))
				}
				for i := range r.items {
					item := &r.items[i]
					r.logos.add(item.ID, item.IconSVG)
					if known[item.ID] || item.Disabled || item.Problem != "" {
						continue
					}
					bundle, err := extensions.Load(ctx, backend, item.ID)
					if err != nil {
						item.Problem = err.Error()
					} else {
						if r.bundles == nil {
							r.bundles = make(map[string]*extensions.Bundle)
						}
						r.bundles[item.ID] = bundle
					}
					if ctx.Err() != nil {
						return
					}
				}
			}
		}
	}()
}

func (model *workspaceModel) pollMarketplace() bool {
	m := model.market
	if m == nil {
		return false
	}
	changed := false
	for id, task := range m.pending {
		select {
		case <-task.done:
			task.cancel()
			changed = true
			ok := model.applyMarketResult(&task.result)
			if len(task.updates) != 0 {
				if !ok {
					task.failed++
				}
				task.completed++
				if task.completed < len(task.updates) {
					model.runMarketTask(task, pencodeMarketUpdateAll, "", "")
					continue
				}
				view := model.marketView(task.result.owner)
				view.feedback = fmt.Sprintf(model.tr("更新完成，成功 %d 个，失败 %d 个"), task.completed-task.failed, task.failed)
			}
			delete(m.pending, id)
		default:
		}
	}
	return model.pollMarketCatalog() || changed
}

func (model *workspaceModel) applyMarketResult(result *pencodeMarketResult) bool {
	m := model.market
	view := model.marketView(result.owner)
	if result.err != nil {
		view.feedback = fmt.Sprintf(model.tr("操作失败：%v"), result.err)
		if result.id != "" {
			view.feedback = result.id + " · " + view.feedback
		}
		model.logProjectOutput(result.owner, extensions.MarketplaceOutputChannelName, "[ERROR] "+view.feedback)
		return false
	}
	if result.op == pencodeMarketOpenDirectory {
		view.feedback = ""
		return true
	}
	read := result.op == pencodeMarketRead || result.op == pencodeMarketRefresh
	if read {
		m.items, m.directory, m.installedLogos = result.items, result.directory, result.logos
		if m.platform != result.platform {
			m.platform, m.listings, m.catalogLogos = result.platform, result.catalog.Listings, result.catalog.logos
			m.catalogDue = result.catalog.CheckedAt.Add(pencodeMarketRefreshInterval)
		}
		if result.op == pencodeMarketRefresh {
			m.catalogDue = time.Time{}
		}
	} else {
		if logo, ok := result.logos[result.id]; ok {
			if m.installedLogos == nil {
				m.installedLogos = result.logos
			} else {
				m.installedLogos[result.id] = logo
			}
		} else {
			delete(m.installedLogos, result.id)
		}
		// Each mutation publishes only its own item. Other tasks can finish in any order.
		i, exists := slices.BinarySearchFunc(m.items, result.id, func(item extensions.Installed, id string) int {
			return strings.Compare(item.ID, id)
		})
		if result.op == pencodeMarketUninstall {
			if exists {
				m.items = slices.Delete(m.items, i, i+1)
			}
			model.removeExtension(result.id)
		} else if exists {
			m.items[i] = result.items[0]
		} else {
			m.items = slices.Insert(m.items, i, result.items[0])
		}
	}
	if result.op == pencodeMarketUpdate {
		model.unloadExtension(result.id)
		model.setExtensionState(result.id, 0)
	}
	var present map[string]bool
	if read {
		present = make(map[string]bool, len(result.items))
	}
	loadError := ""
	for _, item := range result.items {
		if present != nil {
			present[item.ID] = true
			if item.Problem != "" {
				model.logProjectOutput(result.owner, extensions.MarketplaceOutputChannelName, "[ERROR] "+item.ID+": "+item.Problem)
			}
		}
		bundle := result.bundles[item.ID]
		if item.Disabled {
			if model.extensionStates[item.ID] != pencodeExtensionDisabled {
				model.unloadExtension(item.ID)
			}
			model.setExtensionState(item.ID, pencodeExtensionDisabled)
		}
		if item.Disabled || bundle == nil || model.extensionStates[item.ID] == pencodeExtensionLoaded {
			bundle.Close()
			continue
		}
		if err := model.importExtension(bundle); err != nil {
			bundle.Close()
			loadError = fmt.Sprintf(model.tr("扩展 %s 加载失败：%v"), item.ID, err)
		} else {
			model.setExtensionState(item.ID, pencodeExtensionLoaded)
		}
	}
	switch result.op {
	case pencodeMarketRead, pencodeMarketRefresh:
		for id, state := range model.extensionStates {
			if !present[id] && state != pencodeExtensionRemoved {
				model.removeExtension(id)
			}
		}
		view.feedback = ""
		model.logProjectOutput(result.owner, extensions.MarketplaceOutputChannelName, "[INFO] Installed extensions: "+strconv.Itoa(len(m.items)))
	case pencodeMarketUninstall:
		view.feedback = model.tr("扩展已卸载")
	case pencodeMarketInstall, pencodeMarketDownload:
		view.feedback = model.tr("扩展已安装")
		if result.op == pencodeMarketInstall && view.selected == result.selected {
			view.selected = result.id
		}
	case pencodeMarketUpdate:
		view.feedback = model.tr("扩展已更新")
	case pencodeMarketEnable:
		view.feedback = model.tr("扩展已启用")
	case pencodeMarketDisable:
		view.feedback = model.tr("扩展已禁用")
	}
	if loadError != "" {
		view.feedback = loadError
	}
	if view.feedback != "" {
		if result.id != "" {
			view.feedback = result.id + " · " + view.feedback
		}
		level := "[INFO] "
		if loadError != "" {
			level = "[ERROR] "
		}
		model.logProjectOutput(result.owner, extensions.MarketplaceOutputChannelName, level+view.feedback)
	}
	m.revision++
	return loadError == ""
}

func (model *workspaceModel) handleMarketplaceEvent(c *module.ContentEventContext[appProps, appState]) bool {
	m := model.market
	if m == nil {
		return false
	}
	switch c.Ref {
	case "open-marketplace", "launcher-extensions":
		m.open = !m.open
		m.menuID, m.confirming = "", false
		if m.open {
			model.settingsOpen, model.quickOpen, model.findOpen, model.capturingShortcut = false, false, false, false
			model.clearFindCache()
			if model.session != nil && model.session.connection != nil {
				model.session.connection.open, model.session.connection.formOpen = false, false
			}
			m.catalogStarted = true
			if m.platform[0] == "" {
				model.startMarketOperation(pencodeMarketRead, "", "")
			}
		}
	case "close-marketplace":
		model.closeMarketplace()
	case "market-search":
		m.menuID, m.confirming = "", false
		m.filter = c.Event.Value
		m.revision++
	case "market-refresh":
		m.menuID, m.confirming = "", false
		m.catalogStarted = true
		model.startMarketOperation(pencodeMarketRefresh, "", "")
	case "market-open-directory", "market-menu-directory":
		m.menuID, m.confirming = "", false
		model.startMarketOperation(pencodeMarketOpenDirectory, "", "")
	case "market-install":
		if m.pending[""] != nil || model.app == nil || model.app.Context == nil {
			return true
		}
		source, err := model.app.OpenFolder(window.FileDialogOptions{Title: model.tr("选择扩展目录（包含 resources/extension.json）"), DefaultPath: model.lastDirectory})
		if err != nil {
			m.feedback = fmt.Sprintf(model.tr("选择扩展失败：%v"), err)
		} else if source != "" {
			model.startMarketOperation(pencodeMarketInstall, source, "")
		}
	case "market-update-all":
		model.startMarketOperation(pencodeMarketUpdateAll, "", "")
	case "market-download":
		m.menuID, m.confirming = "", false
		if m.download && m.rowsRevision == m.revision {
			op := pencodeMarketDownload
			if m.selectedItem != nil {
				op = pencodeMarketUpdate
			}
			model.startMarketOperation(op, "", m.selectedListing.Name)
		}
	case "market-more", "market-cancel":
		if c.Ref == "market-more" && m.menuID == "" && m.selectedItem != nil && m.rowsRevision == m.revision {
			m.menuID = m.selected
			m.menuStyle = model.marketMenuPlacement()
		} else {
			m.menuID = ""
		}
		m.confirming = false
	case "market-uninstall", "market-confirm":
		if m.menuID == m.selected && m.selectedItem != nil && m.rowsRevision == m.revision {
			if c.Ref == "market-uninstall" {
				m.confirming = true
			} else if m.confirming {
				m.menuID, m.confirming = "", false
				model.startMarketOperation(pencodeMarketUninstall, "", m.selected)
			}
		}
	case "market-toggle":
		m.menuID, m.confirming = "", false
		if m.selectedItem != nil && m.rowsRevision == m.revision {
			op := pencodeMarketDisable
			if m.selectedItem.Disabled {
				op = pencodeMarketEnable
			}
			model.startMarketOperation(op, "", m.selectedItem.ID)
		}
	default:
		tab := slices.Index(marketTabRefs[:], c.Ref)
		if tab < 0 {
			return false
		}
		if m.tab != pencodeMarketTab(tab) {
			m.menuID, m.confirming = "", false
			m.tab = pencodeMarketTab(tab)
			m.revision++
		}
	}
	return true
}

func (model *workspaceModel) closeMarketplace() {
	if model.market == nil {
		return
	}
	model.market.open = false
	model.market.menuID, model.market.confirming = "", false
	if model.fontResources != nil {
		if entity, ok := model.fontResources.HTMLControl(model.surface, "marketplace-button"); ok {
			model.fontResources.Focus(entity)
		}
	}
}

func (model *workspaceModel) handleMarketplaceKeys(world *module.Content, state *input.State) bool {
	m := model.market
	if model.uiKey(state, input.KeyEscape) {
		if m.menuID == "" {
			model.closeMarketplace()
		} else {
			m.menuID, m.confirming = "", false
			if button, ok := world.HTMLControl(model.surface, "market-more"); ok {
				world.Focus(button)
			}
		}
		return true
	}
	if m.menuID == "" || m.confirming {
		return false
	}
	down := model.uiKey(state, input.KeyDown)
	if !down && !model.uiKey(state, input.KeyUp) {
		return false
	}
	remove, _ := world.HTMLControl(model.surface, "market-uninstall")
	if !model.remoteWorkspace() && m.directory != "" && len(m.pending) == 0 {
		dir, _ := world.HTMLControl(model.surface, "market-menu-directory")
		if focused := world.FocusedControl(); focused == remove || focused != dir && down {
			return world.Focus(dir)
		}
	}
	return world.Focus(remove)
}

func (model *workspaceModel) marketMenuPlacement() string {
	world := model.fontResources
	panel, _ := world.HTMLNode(model.surface, "marketplace-panel")
	area, _ := panel.Bounds()
	anchor, _ := model.extensionAnchorBounds(world, "market-more")
	// Absolute offsets start inside the panel border. Reserve room for translated labels.
	const width, height, gap, border = 280, 70, 4, 1
	x := max(gap, min(anchor.X-area.X-border, area.Width-width-gap))
	y := anchor.Y - area.Y - border + anchor.Height + gap
	if y+height > area.Height-gap {
		y = max(gap, anchor.Y-area.Y-border-height-gap)
	}
	return languagePopupStyle(x, y)
}

func renderPencodeMarketItem(c module.ContentRenderContext[pencodeMarketProps, struct{}], view *htmlui.View) {
	p := c.Props
	if p == nil {
		return
	}
	class := "pencode-market-item"
	if p.Selected {
		class += " selected"
	}
	view.Attr("item", "class", class)
	view.Attr("item", "aria-pressed", boolAttribute(p.Selected))
	view.Attr("item", "aria-busy", boolAttribute(p.Busy))
	view.Attr("logo", "src", p.Logo)
	view.Attr("state", "data-state", p.State)
	view.Attr("state", "title", p.StateLabel)
	view.Attr("state", "aria-label", p.StateLabel)
	setPanelVisible(view, "state", p.State != "")
	view.Text("state", p.StateLabel)
	view.Text("name", p.Name)
	view.Text("description", p.Description)
	view.Event("item", htmlui.EventClick)
}

func handlePencodeMarketItem(c *module.ContentEventContext[pencodeMarketProps, struct{}]) {
	p := c.Props
	if p == nil || p.Model == nil || p.Model.market == nil {
		return
	}
	p.Model.market.menuID, p.Model.market.confirming = "", false
	p.Model.market.selected = p.ID
	p.Model.market.revision++
	markPencodeRootDirtyByModel(c.World, p.Model)
}

func (model *workspaceModel) renderMarketplace(view *htmlui.View, definition *htmlui.Definition[pencodeMarketProps, struct{}]) {
	m := model.market
	view.Event("open-marketplace", htmlui.EventClick)
	view.Event("close-marketplace", htmlui.EventClick)
	for _, ref := range marketTabRefs {
		view.Event(ref, htmlui.EventClick)
	}
	view.Event("market-update-all", htmlui.EventClick)
	view.Event("market-refresh", htmlui.EventClick)
	view.Event("market-open-directory", htmlui.EventClick)
	view.Event("market-install", htmlui.EventClick)
	for _, ref := range [...]string{"market-more", "market-menu-directory", "market-uninstall", "market-confirm", "market-cancel"} {
		view.Event(ref, htmlui.EventClick)
	}
	view.Event("market-download", htmlui.EventClick)
	view.Event("market-toggle", htmlui.EventClick)
	view.Event("market-search", htmlui.EventInput)
	if m == nil || !m.open {
		view.Attr("marketplace-panel", "hidden", "")
		view.Attr("open-marketplace", "aria-expanded", "false")
		return
	}
	view.RemoveAttr("marketplace-panel", "hidden")
	view.Attr("open-marketplace", "aria-expanded", "true")
	global := m.pending[""]
	view.Attr("marketplace-panel", "aria-busy", boolAttribute(global != nil || m.catalogTask != nil))
	view.Attr("market-search", "value", m.filter)
	feedback := m.feedback
	if feedback == "" && m.catalogError != nil && m.catalogTask == nil && global == nil {
		feedback = fmt.Sprintf(model.tr("扩展源加载失败：%v"), m.catalogError)
	}
	view.Text("market-feedback", feedback)
	setPanelVisible(view, "market-feedback", feedback != "")
	view.Text("market-directory", m.directory)
	view.Attr("market-directory", "title", m.directory)
	local := !model.remoteWorkspace()
	setPanelVisible(view, "market-open-directory", local)
	setPanelVisible(view, "market-menu-directory", local)
	setDisabled := func(ref string, disabled bool) {
		if disabled {
			view.Attr(ref, "disabled", "")
		} else {
			view.RemoveAttr(ref, "disabled")
		}
	}
	setDisabled("market-install", global != nil)
	setDisabled("market-refresh", len(m.pending) != 0 || m.catalogTask != nil)
	setDisabled("market-open-directory", len(m.pending) != 0 || m.directory == "")
	setDisabled("market-menu-directory", len(m.pending) != 0 || m.directory == "")
	if m.rowsModel != model || m.rowsRevision != m.revision || m.rowsTheme != model.workbenchTheme || m.rowsLocale != model.locale.ID {
		model.cacheMarketRows()
	}
	view.Attr("market-body", "aria-labelledby", marketTabRefs[m.tab])
	for tab, ref := range marketTabRefs {
		view.Attr(ref, "aria-selected", boolAttribute(m.tab == pencodeMarketTab(tab)))
	}
	for i, ref := range [...]string{"market-all-count", "market-installed-count", "market-uninstalled-count", "market-update-count"} {
		view.Text(ref, m.counts[i])
	}
	setPanelVisible(view, "market-update-count", len(m.updates) > 0)
	setPanelVisible(view, "market-update-all", len(m.updates) > 0)
	setDisabled("market-update-all", len(m.updates) == 0 || len(m.pending) != 0 || m.catalogTask != nil)
	// A batch reserves the whole market, but only its current target is updating.
	batchID := ""
	if global != nil && len(global.updates) != 0 {
		batchID = global.updates[global.completed].Name
	}
	var selectedTask *pencodeMarketTask
	otherTasks := len(m.pending)
	for _, row := range m.rows {
		task := m.pending[row.ID]
		if row.ID == batchID {
			task = global
		}
		if row.Selected {
			selectedTask = task
		}
		if task != nil && task.result.op.installsPackage() {
			row.Busy = true
			if row.State == "" {
				row.State, row.StateLabel = "install", model.tr("安装")
			}
			otherTasks--
		}
		view.AppendComponentChild("market-list", componentKey(row.ID), definition, row, struct{}{})
	}
	// Include operations with no visible row, e.g. a new local package.
	view.Attr("market-refresh", "aria-busy", boolAttribute(otherTasks != 0 || m.catalogTask != nil))
	downloadLabel := model.tr("安装扩展")
	if m.selectedItem != nil {
		downloadLabel = model.tr("更新扩展")
	}
	view.Text("market-download", downloadLabel)
	installed := m.selectedItem != nil
	busy := global != nil || selectedTask != nil
	setPanelVisible(view, "market-download", m.download)
	setDisabled("market-download", busy || !m.download)
	for _, ref := range [...]string{"market-toggle", "market-more", "market-uninstall", "market-confirm"} {
		setDisabled(ref, busy || !installed)
	}
	enabled := installed && !m.selectedItem.Disabled
	label := model.tr("禁用")
	if !enabled {
		label = model.tr("启用")
	}
	view.Text("market-toggle", label)
	view.Attr("market-toggle", "data-enable", boolAttribute(!enabled))
	setPanelVisible(view, "market-toggle", installed)
	setPanelVisible(view, "market-more", installed)
	menu := installed && m.menuID == m.selected
	open := menu && !m.confirming
	view.Attr("market-more", "aria-expanded", boolAttribute(open))
	setPanelVisible(view, "market-menu", open)
	if open {
		view.Attr("market-menu", "style", m.menuStyle)
	}
	setPanelVisible(view, "market-confirmation", menu && m.confirming)
	if menu && m.confirming {
		view.Text("market-prompt", fmt.Sprintf(model.tr("确认卸载 %s？"), m.details[0]))
	}
	setPanelVisible(view, "market-empty", len(m.rows) == 0)
	setPanelVisible(view, "market-actions", installed || m.download)
	setPanelVisible(view, "market-logo", m.selectedLogo != "")
	view.Attr("market-logo", "src", m.selectedLogo)
	setPanelVisible(view, "market-info", m.selected != "")
	view.Text("market-id", m.selected)
	version := ""
	if m.selectedListing != nil {
		version = m.selectedListing.Version
	}
	view.Text("market-latest", version)
	setPanelVisible(view, "market-version-row", version != "")
	setPanelVisible(view, "market-path-row", m.details[4] != "")
	setPanelVisible(view, "market-badge", m.selected != "")
	view.Attr("market-badge", "data-enabled", boolAttribute(enabled && !busy && m.selectedItem.Problem == "" && (m.selectedListing == nil || m.selectedListing.Problem == "")))
	details := m.details
	if selectedTask != nil {
		details[3] = selectedTask.status
	}
	for i, ref := range [...]string{"market-name", "market-meta", "market-description", "market-status", "market-path"} {
		view.Text(ref, details[i])
	}
}

func (model *workspaceModel) cacheMarketRows() {
	m := model.market
	m.rowsModel, m.rowsRevision = model, m.revision
	m.rowsTheme, m.rowsLocale = model.workbenchTheme, model.locale.ID
	clear(m.rows)
	m.rows = m.rows[:0]
	clear(m.updates)
	m.updates = m.updates[:0]
	if m.installedByID == nil && len(m.items) != 0 {
		m.installedByID = make(map[string]marketInstalledRow, len(m.items))
	}
	clear(m.installedByID)
	m.selectedItem, m.selectedListing, m.download, m.selectedLogo = nil, nil, false, ""
	var selected extensions.Installed
	selectedIndex := 0
	var counts [len(marketTabRefs)]int
	add := func(item *extensions.Installed, tab pencodeMarketTab) int {
		if m.filter != "" && !pencodeContainsFold(item.Name, m.filter) &&
			!pencodeContainsFold(item.ID, m.filter) && !pencodeContainsFold(item.Publisher, m.filter) && !pencodeContainsFold(item.Description, m.filter) {
			return -1
		}
		counts[tab]++
		if m.tab != tab && (m.tab != marketAll || tab == marketUpdates) {
			return -1
		}
		if len(m.rows) == 0 || item.ID == m.selected {
			selected, selectedIndex = *item, len(m.rows)
		}
		row := pencodeMarketProps{Model: model, ID: item.ID, Name: item.Label(), Description: item.Description, Logo: model.marketLogoSource(item.ID)}
		if tab == marketInstalled {
			if item.Disabled {
				row.State, row.StateLabel = "disabled", model.tr("已禁用")
			} else {
				row.State, row.StateLabel = "installed", model.tr("已安装")
			}
		}
		m.rows = append(m.rows, row)
		return len(m.rows) - 1
	}
	for i := range m.items {
		item := &m.items[i]
		m.installedByID[item.ID] = marketInstalledRow{item, add(item, marketInstalled)}
	}
	// Mark existing rows as we visit each listing. Update-all remains independent of search.
	for i := range m.listings {
		l := &m.listings[i]
		download := l.URL != "" && l.Problem == ""
		if installed, ok := m.installedByID[l.Name]; ok {
			download = download && l.NewerThan(installed.item.Version)
			if download {
				m.updates = append(m.updates, l)
				index := installed.index
				if m.tab == marketUpdates {
					index = add(installed.item, marketUpdates)
				}
				if index >= 0 {
					m.rows[index].State, m.rows[index].StateLabel = "update", model.tr("更新")
				}
			}
		} else {
			add(&extensions.Installed{ExtensionManifest: extensions.Manifest{
				ID: l.Name, Name: l.DisplayName, Version: l.Version, Publisher: l.Publisher, Description: l.Description,
			}}, marketUninstalled)
		}
		if l.Name == selected.ID {
			m.selectedListing, m.download = l, download
		}
	}
	counts[marketAll] = counts[marketInstalled] + counts[marketUninstalled]
	counts[marketUpdates] = len(m.updates)
	for i, n := range counts {
		m.counts[i] = strconv.Itoa(n)
	}
	if m.menuID != selected.ID {
		m.menuID, m.confirming = "", false
	}
	if len(m.rows) == 0 {
		m.selected = ""
		m.details = [5]string{model.tr("没有找到扩展")}
		if m.tab == marketUpdates && len(m.updates) == 0 {
			m.details[0] = model.tr("暂无可用更新")
		} else if m.tab == marketAll && m.filter == "" {
			m.details = [5]string{model.tr("暂无扩展"), "", model.tr("刷新扩展市场，或从本地目录安装扩展。")}
		}
		return
	}
	m.rows[selectedIndex].Selected = true
	m.selected = selected.ID
	m.selectedLogo = m.rows[selectedIndex].Logo
	m.selectedItem = m.installedByID[selected.ID].item
	model.cacheMarketDetails(&selected)
}

func (model *workspaceModel) cacheMarketDetails(selected *extensions.Installed) {
	m := model.market
	meta := selected.Publisher
	if selected.Version != "" {
		if meta != "" {
			meta += " · "
		}
		meta += "v" + strings.TrimPrefix(selected.Version, "v")
	}
	status := model.tr("已启用")
	if m.selectedItem == nil {
		status = model.tr("未安装")
	}
	if selected.Disabled {
		status = model.tr("已禁用")
	}
	if selected.Problem != "" {
		status = fmt.Sprintf(model.tr("扩展需要检查：%s"), selected.Problem)
	}
	if listing := m.selectedListing; listing != nil {
		if listing.Problem != "" {
			message := "版本信息获取失败：%s"
			if m.selectedItem != nil {
				message = "更新检查失败：%s"
				if !selected.Disabled && selected.Problem == "" {
					status = model.tr("已安装")
				}
			}
			status += " · " + fmt.Sprintf(model.tr(message), listing.Problem)
		} else if m.selectedItem != nil && m.download {
			status += " · " + fmt.Sprintf(model.tr("可更新至 %s"), listing.Version)
		}
	}
	m.details = [5]string{selected.Label(), meta, selected.Description, status, selected.Path}
}
