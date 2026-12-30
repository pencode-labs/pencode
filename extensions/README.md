# Extension releases

Each extension is an independent repository and publishes its own GitHub Release
when a version tag such as `v0.1.0` is pushed. Workflows test before publishing unless the tagged commit includes `[skip tests]`,
and build Linux (`linux`), macOS (`darwin`) and Windows (`windows`), each for `amd64`
and `arm64`. Tags with a prerelease suffix create GitHub prereleases.

The fixed asset format is `<extension-id>-<tag>-<os>-<arch>.zip`, plus one
`SHA256SUMS` per release. ZIPs contain exactly one top-level `<extension-id>/`
directory with `resources/extension.json`, the entry point, README, license and
resource notices. Manifest versions follow the tag without `v`. Go entries live
in `bin/` and use `.exe` on Windows; Office Viewer includes its bundled JavaScript
in `dist/` and `package.json`, with no development dependencies.

The extension marketplace caches the official catalog and GitHub release metadata
for the workspace server's platform. Opening the marketplace reuses the cache
across app restarts. Select **Refresh** to check for updates immediately. After
the first opening, Pencode checks every six hours while the app is running,
including when the marketplace is closed. [Official catalog](https://pencode-labs.github.io/extensions/extensions.json)

Select **Install extension** to install an extension, or **Update extension** when
a newer version is available. Pencode selects
the **workspace server's** OS and architecture, downloads and extracts its ZIP,
checks its release digest when provided, and validates the manifest and resources
before publishing. Updates preserve the enabled/disabled state and reload enabled
extensions immediately; failed validation leaves the installed package intact.
The local-directory installation option remains available.

### Marketplace logos

Set `"icon": "resources/logo.svg"` in `resources/extension.json`. The path is relative to the extension root and must be under `resources/`. Use an SVG up to 64 KiB with intrinsic dimensions from 1 to 256 pixels. The packaging scripts include the entire resources directory. This logo is independent of action and file icons.

The workspace server supplies the logo with installed metadata, even when the extension is disabled. Before installation a catalog entry can supply `icon` as a `data:image/svg+xml;base64,...` URI under the same limits. Pencode never fetches external image URLs for these entries. The client uses the packaged icon first, then the catalog icon, then a bundled logo or the current theme’s default extension icon. Keep the offline copies in `resources/workbench/assets/marketplace/` synchronized with the eight bundled extensions.

### Manual installation

For manual installation, download for the **workspace server's** OS and architecture and extract directly
into `~/.pencode/extensions/` (`%USERPROFILE%/.pencode/extensions/` on Windows).
For example:

```sh
sha256sum --check --ignore-missing SHA256SUMS
unzip docker-v0.1.0-linux-amd64.zip -d ~/.pencode/extensions/
```

This creates `~/.pencode/extensions/docker/resources/extension.json` and
`~/.pencode/extensions/docker/bin/docker`. Preserve executable permissions when
extracting on Linux/macOS. Restart Pencode to discover the extension. You can also
use the extension manager to install the extracted `docker/` directory. Install
on the remote server for a remote workspace.

| Extension | Downloads | Runtime requirements |
| --- | --- | --- |
| Codex Agent | [Releases](https://github.com/pencode-labs/codex/releases) | Codex CLI and its configured account |
| Docker | [Releases](https://github.com/pencode-labs/docker/releases) | Docker CLI and an accessible Docker daemon |
| Markdown Preview | [Releases](https://github.com/pencode-labs/markdown-preview/releases) | No additional runtime |
| Material Icons | [Releases](https://github.com/pencode-labs/material-icons/releases) | No additional runtime |
| Office Viewer | [Releases](https://github.com/pencode-labs/office-viewer/releases) | Node.js 22+ or Bun |
| Quick Commands | [Releases](https://github.com/pencode-labs/quick-commands/releases) | No additional runtime |
| UI Demo | [Releases](https://github.com/pencode-labs/ui-demo/releases) | No additional runtime |
| Web Server | [Releases](https://github.com/pencode-labs/web-server/releases) | No additional runtime |

Release packages target Pencode's PEB v20 SDK (Pencode `v0.1.0-rc.5`). Go modules
pin the published SDK dependency; Office Viewer's workflow checks out the matching
TypeScript SDK commit before `npm ci`. Its six platform assets use the same
portable bundled JavaScript. Using a downloaded Go extension does not require a
Go toolchain unless the extension itself manages Go tools.
