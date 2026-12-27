package workbench

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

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
	filter, selected, feedback string
	tab                        pencodeMarketTab
	open                       bool
}

// Catalog updates and installations continue when the foreground project changes.
type pencodeMarketplace struct {
	project         *pencodeProject
	rowsModel       *workspaceModel
	installedByID   map[string]*extensions.Installed
	selectedItem    *extensions.Installed
	selectedListing *extensions.Listing
	catalogTask     *pencodeMarketCatalogTask
	catalogError    error
	source          extensions.Marketplace
	catalogDue      time.Time
	cacheDirectory  string
	platform        [2]string
	listings        []extensions.Listing
	updates         []*extensions.Listing
	pending         map[string]*pencodeMarketTask // Empty ID reserves a catalog-wide operation.
	details         [5]string
	pencodeMarketplaceView
	directory              string // Backend path; only local workspaces can open it.
	items                  []extensions.Installed
	rows                   []pencodeMarketProps
	revision, rowsRevision uint64
	catalogStarted         bool
	download               bool
}

type pencodeMarketProps struct {
	Model                 *workspaceModel
	ID, Name, Description string
	Selected              bool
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
			model.logOutput(extensions.MarketplaceOutputChannelName, "[Error] "+m.feedback)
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
	view := model.marketView(owner)
	view.feedback = status
	if id != "" {
		view.feedback = id + " · " + status
	}
	if len(task.updates) != 0 {
		view.feedback = fmt.Sprintf("%d/%d · %s", task.completed+1, len(task.updates), view.feedback)
	}
	model.logProjectOutput(owner, extensions.MarketplaceOutputChannelName, "[Info] "+view.feedback)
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
		model.logProjectOutput(result.owner, extensions.MarketplaceOutputChannelName, "[Error] "+view.feedback)
		return false
	}
	if result.op == pencodeMarketOpenDirectory {
		view.feedback = ""
		return true
	}
	read := result.op == pencodeMarketRead || result.op == pencodeMarketRefresh
	if read {
		m.items, m.directory = result.items, result.directory
		if m.platform != result.platform {
			m.platform, m.listings = result.platform, result.catalog.Listings
			m.catalogDue = result.catalog.CheckedAt.Add(pencodeMarketRefreshInterval)
		}
		if result.op == pencodeMarketRefresh {
			m.catalogDue = time.Time{}
		}
	} else {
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
				model.logProjectOutput(result.owner, extensions.MarketplaceOutputChannelName, "[Error] "+item.ID+": "+item.Problem)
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
		model.logProjectOutput(result.owner, extensions.MarketplaceOutputChannelName, "[Info] Installed extensions: "+strconv.Itoa(len(m.items)))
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
		level := "[Info] "
		if loadError != "" {
			level = "[Error] "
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
	case "open-marketplace":
		m.open = !m.open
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
		m.filter = c.Event.Value
		m.revision++
	case "market-refresh":
		m.catalogStarted = true
		model.startMarketOperation(pencodeMarketRefresh, "", "")
	case "market-open-directory":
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
		if m.download && m.rowsRevision == m.revision {
			op := pencodeMarketDownload
			if m.selectedItem != nil {
				op = pencodeMarketUpdate
			}
			model.startMarketOperation(op, "", m.selectedListing.Name)
		}
	case "market-uninstall":
		if m.selectedItem != nil && m.rowsRevision == m.revision {
			model.startMarketOperation(pencodeMarketUninstall, "", m.selected)
		}
	case "market-toggle":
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
	if model.fontResources != nil {
		if entity, ok := model.fontResources.HTMLControl(model.surface, "marketplace-button"); ok {
			model.fontResources.Focus(entity)
		}
	}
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
	view.Text("name", p.Name)
	view.Text("description", p.Description)
	view.Event("item", htmlui.EventClick)
}

func handlePencodeMarketItem(c *module.ContentEventContext[pencodeMarketProps, struct{}]) {
	p := c.Props
	if p == nil || p.Model == nil || p.Model.market == nil {
		return
	}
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
	view.Event("market-uninstall", htmlui.EventClick)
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
	view.Attr("marketplace-panel", "aria-busy", boolAttribute(m.pending[""] != nil || m.catalogTask != nil))
	view.Attr("market-search", "value", m.filter)
	feedback := m.feedback
	if feedback == "" {
		if m.catalogTask != nil {
			feedback = model.tr("正在读取扩展…")
		} else if m.catalogError != nil {
			feedback = fmt.Sprintf(model.tr("扩展源加载失败：%v"), m.catalogError)
		}
	}
	view.Text("market-feedback", feedback)
	view.Text("market-directory", m.directory)
	if model.remoteWorkspace() {
		view.Attr("market-open-directory", "hidden", "")
	} else {
		view.RemoveAttr("market-open-directory", "hidden")
	}
	setDisabled := func(ref string, disabled bool) {
		if disabled {
			view.Attr(ref, "disabled", "")
		} else {
			view.RemoveAttr(ref, "disabled")
		}
	}
	setDisabled("market-install", m.pending[""] != nil)
	setDisabled("market-refresh", len(m.pending) != 0 || m.catalogTask != nil)
	setDisabled("market-open-directory", len(m.pending) != 0 || m.directory == "")
	if m.rowsModel != model || m.rowsRevision != m.revision {
		model.cacheMarketRows()
	}
	view.Attr("market-body", "aria-labelledby", marketTabRefs[m.tab])
	for tab, ref := range marketTabRefs {
		view.Attr(ref, "aria-selected", boolAttribute(m.tab == pencodeMarketTab(tab)))
	}
	if len(m.updates) > 0 {
		view.Text("market-update-count", strconv.Itoa(len(m.updates)))
		view.RemoveAttr("market-update-count", "hidden")
		view.RemoveAttr("market-update-all", "hidden")
	} else {
		view.Attr("market-update-count", "hidden", "")
		view.Attr("market-update-all", "hidden", "")
	}
	setDisabled("market-update-all", len(m.updates) == 0 || len(m.pending) != 0 || m.catalogTask != nil)
	for _, row := range m.rows {
		view.AppendComponentChild("market-list", componentKey(row.ID), definition, row, struct{}{})
	}
	downloadLabel := model.tr("安装扩展")
	if m.selectedItem != nil {
		downloadLabel = model.tr("更新扩展")
	}
	view.Text("market-download", downloadLabel)
	if m.download {
		view.RemoveAttr("market-download", "hidden")
	} else {
		view.Attr("market-download", "hidden", "")
	}
	busy := m.pending[""] != nil || m.pending[m.selected] != nil
	setDisabled("market-download", busy || !m.download)
	setDisabled("market-uninstall", busy || m.selectedItem == nil)
	label := model.tr("禁用扩展")
	if m.selectedItem != nil && m.selectedItem.Disabled {
		label = model.tr("启用扩展")
	}
	view.Text("market-toggle", label)
	setDisabled("market-toggle", busy || m.selectedItem == nil)
	if len(m.rows) == 0 {
		view.RemoveAttr("market-empty", "hidden")
		view.Attr("market-actions", "hidden", "")
	} else {
		view.Attr("market-empty", "hidden", "")
		view.RemoveAttr("market-actions", "hidden")
	}
	details := m.details
	if task := m.pending[m.selected]; m.selected != "" && task != nil {
		details[3] = task.status
	}
	for i, ref := range [...]string{"market-name", "market-meta", "market-description", "market-status", "market-path"} {
		view.Text(ref, details[i])
	}
}

func (model *workspaceModel) cacheMarketRows() {
	m := model.market
	m.rowsModel, m.rowsRevision = model, m.revision
	clear(m.rows)
	m.rows = m.rows[:0]
	clear(m.updates)
	m.updates = m.updates[:0]
	if m.installedByID == nil && len(m.items) != 0 {
		m.installedByID = make(map[string]*extensions.Installed, len(m.items))
	}
	clear(m.installedByID)
	m.selectedItem, m.selectedListing, m.download = nil, nil, false
	var selected extensions.Installed
	selectedIndex := 0
	add := func(item extensions.Installed) {
		if m.filter != "" && !pencodeContainsFold(item.Name, m.filter) &&
			!pencodeContainsFold(item.ID, m.filter) && !pencodeContainsFold(item.Description, m.filter) {
			return
		}
		if len(m.rows) == 0 || item.ID == m.selected {
			selected, selectedIndex = item, len(m.rows)
		}
		m.rows = append(m.rows, pencodeMarketProps{Model: model, ID: item.ID, Name: item.Label(), Description: item.Description})
	}
	for i := range m.items {
		item := &m.items[i]
		m.installedByID[item.ID] = item
		if m.tab == marketAll || m.tab == marketInstalled {
			add(*item)
		}
	}
	// Count all actionable updates, independent of the visible tab and search.
	for i := range m.listings {
		l := &m.listings[i]
		download := l.URL != "" && l.Problem == ""
		if item := m.installedByID[l.Name]; item != nil {
			download = download && l.NewerThan(item.Version)
			if download {
				m.updates = append(m.updates, l)
				if m.tab == marketUpdates {
					add(*item)
				}
			}
		} else if m.tab == marketAll || m.tab == marketUninstalled {
			add(extensions.Installed{ExtensionManifest: extensions.Manifest{
				ID: l.Name, Name: l.DisplayName, Version: l.Version, Publisher: l.Publisher, Description: l.Description,
			}})
		}
		if l.Name == selected.ID {
			m.selectedListing, m.download = l, download
		}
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
	m.selectedItem = m.installedByID[selected.ID]
	model.cacheMarketDetails(&selected)
}

func (model *workspaceModel) cacheMarketDetails(selected *extensions.Installed) {
	m := model.market
	meta := selected.ID
	if selected.Version != "" {
		meta += " · " + selected.Version
	}
	if selected.Publisher != "" {
		meta += " · " + selected.Publisher
	}
	status := model.tr("已安装")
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
			}
			status += " · " + fmt.Sprintf(model.tr(message), listing.Problem)
		} else if m.selectedItem != nil && m.download {
			status += " · " + fmt.Sprintf(model.tr("可更新至 %s"), listing.Version)
		}
	}
	m.details = [5]string{selected.Label(), meta, selected.Description, status, selected.Path}
}
