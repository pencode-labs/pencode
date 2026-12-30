package workbench

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/onix-engine/onix/images/svg"
	"github.com/pencode-labs/pencode/protocol"
)

type marketLogo struct {
	source string
	data   []byte
}

type marketLogos map[string]marketLogo

// Decode untrusted package and catalog metadata on the loader worker. A bad
// logo never prevents listing, enabling or removing the extension.
func (icons *marketLogos) add(id string, data []byte) {
	if len(data) == 0 || len(data) > protocol.MaxExtensionIconBytes {
		return
	}
	doc, err := svg.Decode(bytes.NewReader(data))
	if err != nil || !(doc.Width >= 1 && doc.Width <= 256 && doc.Height >= 1 && doc.Height <= 256) {
		return
	}
	if *icons == nil {
		*icons = make(marketLogos)
	}
	// A replacement can change the image without changing the ID or version.
	source := fmt.Sprintf("market://%s/%x.svg", id, sha256.Sum256(data))
	(*icons)[id] = marketLogo{source: source, data: data}
}

func (catalog *pencodeMarketCatalog) loadLogos() {
	for i := range catalog.Listings {
		l := &catalog.Listings[i]
		encoded, ok := strings.CutPrefix(l.Icon, "data:image/svg+xml;base64,")
		if !ok || len(encoded) > base64.StdEncoding.EncodedLen(protocol.MaxExtensionIconBytes) {
			continue
		}
		if data, err := base64.StdEncoding.DecodeString(encoded); err == nil {
			catalog.logos.add(l.Name, data)
		}
	}
}

func (m *pencodeMarketplace) logo(id string) marketLogo {
	if icon, ok := m.installedLogos[id]; ok {
		return icon
	}
	return m.catalogLogos[id]
}

// Offline defaults for official extensions, including older releases.
var bundledMarketLogos = map[string]string{
	"codex":            "marketplace/codex.svg",
	"docker":           "marketplace/docker.svg",
	"markdown-preview": "marketplace/markdown-preview.svg",
	"material-icons":   "marketplace/material-icons.svg",
	"office-viewer":    "marketplace/office-viewer.svg",
	"quick-commands":   "marketplace/quick-commands.svg",
	"ui-demo":          "marketplace/ui-demo.svg",
	"web-server":       "marketplace/web-server.svg",
}

func (model *workspaceModel) marketLogoSource(id string) string {
	if logo := model.market.logo(id); logo.source != "" {
		return logo.source
	}
	if src := bundledMarketLogos[id]; src != "" {
		return src
	}
	return model.themedIcon("icons/extensions.svg", "icon.foreground")
}
