package workbench

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/pencode-labs/pencode/extensions"
)

func TestMarketplaceBundledLogos(t *testing.T) {
	_, session := newPencodeTestApp(t)
	model, provider := session.active.model, session.active.icons
	logos, err := filepath.Glob("../resources/workbench/assets/marketplace/*.svg")
	if err != nil || len(logos) == 0 || len(logos) != len(bundledMarketLogos) {
		t.Fatal("missing bundled extension logos", err)
	}
	for _, file := range logos {
		id := strings.TrimSuffix(filepath.Base(file), ".svg")
		source := model.marketLogoSource(id)
		if source != "marketplace/"+id+".svg" {
			t.Errorf("wrong bundled logo for %s: %q", id, source)
		}
		if _, ok := provider.ResolveHTMLImage(source, 54, 54); !ok {
			t.Errorf("could not render %s", file)
		}
		dir := filepath.Join("../extensions", id)
		src, err := os.ReadFile(filepath.Join(dir, "resources/extension.json"))
		if os.IsNotExist(err) {
			continue // Submodules are optional in a source checkout.
		}
		var manifest extensions.Manifest
		if err != nil || json.Unmarshal(src, &manifest) != nil || manifest.ID != id || manifest.Icon == "" {
			t.Fatalf("%s: missing manifest icon", id)
		}
		bundled, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, manifest.Icon))
		if err != nil || !bytes.Equal(bundled, data) {
			t.Fatalf("%s: packaged icon differs from marketplace logo", id)
		}
	}
}

func TestMarketplaceCatalogAndInstalledLogo(t *testing.T) {
	_, session := newPencodeTestApp(t)
	m, model := session.market, session.active.model
	mockMarketplace(t, session)
	m.open = true
	const id = "fixture"
	const icon = `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48"><rect width="48" height="48" fill="red"/></svg>`
	catalog := pencodeMarketCatalog{Listings: []extensions.Listing{{Name: id, Publisher: "Vendor", Icon: "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(icon))}}}
	catalog.loadLogos()
	model.applyMarketCatalog(&pencodeMarketCatalogTask{catalog: catalog})
	check := func() string {
		t.Helper()
		syncMarket(t, model)
		src := m.selectedLogo
		if !strings.HasPrefix(src, "market://fixture/") || len(m.rows) != 1 || m.rows[0].Logo != src || strings.Count(marketMarkup(t, model, "marketplace-panel"), src) != 2 {
			t.Fatalf("list and details must show the same logo: %q", src)
		}
		if _, ok := session.active.icons.ResolveHTMLImage(src, 54, 54); !ok {
			t.Fatal("market logo was not rendered")
		}
		return src
	}
	before := check()
	// Install through a server transaction without running the disabled extension.
	source := t.TempDir()
	if err := os.Mkdir(filepath.Join(source, "resources"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"extension.json": `{"id":"fixture","publisher":"Vendor","icon":"resources/my-logo.svg","disabled":true,"entry":"unused"}`,
		"my-logo.svg":    strings.Replace(icon, "red", "blue", 1),
	} {
		if err := os.WriteFile(filepath.Join(source, "resources", name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	model.startMarketOperation(pencodeMarketInstall, source, "")
	waitPencodeMarket(t, model)
	if check() == before || m.selectedItem == nil || !m.selectedItem.Disabled {
		t.Fatal("disabled package logo did not override the catalog")
	}
	m.filter = "VENDOR"
	m.revision++
	check()
	if m.counts != [4]string{"1", "1", "0", "0"} {
		t.Fatalf("counts after publisher search: %v", m.counts)
	}
	event := func(ref string) {
		model.handleMarketplaceEvent(&module.ContentEventContext[appProps, appState]{Ref: ref})
		syncMarket(t, model)
	}
	event("market-more")
	event("market-uninstall")
	if !m.confirming || len(m.pending) > 0 || !strings.Contains(marketMarkup(t, model, "market-confirmation"), id) {
		t.Fatal("uninstall must show the selected extension before removal")
	}
	event("market-cancel")
	event("market-confirm")
	if len(m.pending) > 0 || m.menuID != "" {
		t.Fatal("canceled uninstall was submitted")
	}
	event("market-more")
	event("market-uninstall")
	event("market-confirm")
	waitPencodeMarket(t, model)
	if check() != before || m.selectedItem != nil {
		t.Fatal("catalog logo was not restored after uninstall")
	}
}

func TestMarketLogoFallback(t *testing.T) {
	var logos marketLogos
	for _, body := range []string{"not svg", `<svg width="4096" height="4096"/>`, `<svg width="24" height="24">`, strings.Repeat(" ", 65536) + `<svg width="24" height="24"/>`} {
		logos.add("bad", []byte(body))
	}
	if len(logos) != 0 {
		t.Fatal("invalid icon became a market image")
	}
	model := workspaceModel{market: &pencodeMarketplace{}}
	if model.marketLogoSource("other") != "icons/extensions.svg" {
		t.Fatal("no default icon for third-party extensions")
	}
}

func TestMarketplaceContextMenuAndBadge(t *testing.T) {
	app, model, _, state := languageInteractionFixture(t)
	model.languages = nil
	m := model.market
	mockMarketplace(t, model.session)
	m.open, m.directory = true, t.TempDir()
	m.items = []extensions.Installed{{ExtensionManifest: extensions.Manifest{ID: "sample", Name: "Sample"}}}
	m.revision++
	markPencodeRootDirtyByModel(model.fontResources, model)
	languageInteractionStep(t, app)
	click := func(ref string) { editorContextClick(t, app, model, state, ref) }
	press := func(key input.KeyCode) {
		state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: key})
		state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: key})
		languageInteractionStep(t, app)
	}
	panel := marketMarkup(t, model, "market-list")
	if !strings.Contains(panel, ">"+model.tr("已安装")+"</span>") || strings.Contains(panel, "✓") {
		t.Fatal("missing installed badge")
	}
	for _, zoom := range []int{100, 150} {
		model.setZoom(model.fontResources, zoom)
		languageInteractionStep(t, app)
		anchor := editorContextBounds(t, model, "market-more")
		before := editorContextBounds(t, model, "market-info")
		click("market-more")
		menu := editorContextBounds(t, model, "market-menu")
		if menu.X < anchor.X-1 || menu.X > anchor.X+1 || menu.Y < anchor.Y+anchor.Height || menu.Y > anchor.Y+anchor.Height+6 || before != editorContextBounds(t, model, "market-info") {
			t.Fatalf("unexpected menu layout at %d%%: anchor=%+v menu=%+v", zoom, anchor, menu)
		}
		click("market-more")
		if m.menuID != "" {
			t.Fatal("second click did not dismiss context menu")
		}
		click("market-more")
		click("market-search")
		if m.menuID != "" || !m.open {
			t.Fatal("outside click should dismiss only the context menu")
		}
		click("market-more")
		press(input.KeyEscape)
		if m.menuID != "" || !m.open {
			t.Fatal("Escape should dismiss only the context menu")
		}
		click("market-more")
		if zoom == 100 {
			click("market-uninstall")
		} else {
			press(input.KeyDown)
			press(input.KeyDown)
			press(input.KeyEnter)
		}
		if !m.confirming || len(m.pending) != 0 {
			t.Fatal("uninstall menu item did not ask for confirmation")
		}
		press(input.KeyEscape)
		if m.menuID != "" || m.confirming || !m.open {
			t.Fatal("Escape should cancel uninstall")
		}
	}
}
