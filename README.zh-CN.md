# Pencode

<img src="resources/icons/pencode.svg" alt="Pencode 标志" width="80" height="80">

使用 Go 编写的代码编辑器，基于 [Onix](https://github.com/onix-engine/onix) 构建桌面界面，通过统一后端支持本地、SSH 与 WebSocket 远程工作区。

[English](README.md) · **简体中文**

[主页](https://pencode-labs.github.io/) · [下载](https://github.com/pencode-labs/pencode/releases)

[运行平台](#运行平台) · [性能](#性能) · [功能](#功能) · [开发环境](#开发环境) · [架构](#架构) · [扩展](#扩展) · [参与贡献](#参与贡献)

## 运行平台

| Windows | macOS | Linux | 浏览器 |
| :---: | :---: | :---: | :---: |
| <img src="docs/images/platforms/windows.svg" width="32" height="32" alt=""> | <img src="docs/images/platforms/macos.svg" width="32" height="32" alt=""> | <img src="docs/images/platforms/linux.png" width="32" height="32" alt=""> | <img src="docs/images/platforms/browser.svg" width="32" height="32" alt=""> |

桌面版为 Windows、macOS 和 Linux 提供 x86-64 与 ARM64 安装包，Linux 使用 `.deb` 格式。浏览器版使用 WebAssembly 和 WebGL 2，通过 WebSocket 连接 Pencode 工作区服务器。[构建与部署说明](#开发环境)

## 性能

内存测试在配备 M4 芯片和 16 GB 内存的 Mac mini 上进行。两款编辑器打开同一个项目和同一个文件。

| 内存占用 | 安装包大小 |
| --- | --- |
| <img src="docs/images/memory-usage.zh-CN.svg" width="440" height="214" alt="Zed 与 Pencode 的内存占用对比，单位为 MB。启动后空闲分别为 106 和 75，打开项目峰值为 200 和 155，打开项目后空闲为 148 和 106，打开文件时为 168 和 135，打开文件后空闲为 148 和 122。"> | <img src="docs/images/installer-size.svg" width="254" height="214" alt="安装包大小，Pencode 为 13 MB，Zed 为 84 MB。"> |

## 工作台

![Pencode 在 macOS 上展示 Go 源码及使用 Material Icons 的项目文件树](docs/images/pencode-workbench.png)

Pencode 将代码编辑、语言工具、终端、Git 和原生进程扩展整合到同一个工作台。客户端／服务端架构让界面留在本机，文件操作和开发工具则在项目所在的设备上执行。

源码已包含下述功能，并使用 Onix 公开的 HTML API。构建前请先阅读[开发环境](#开发环境)。

界面语言：在「**设置 → 外观 → 界面语言**」中即时切换中文、英语、日语、韩语、德语、法语和西班牙语；支持通过扩展添加 JSON 语言包。缺失翻译回退到英文，参见[语言包开发文档](docs/localization.zh-CN.md)。

## 功能

| 领域 | 已实现能力 |
| --- | --- |
| 面板布局 | 在宽屏下，拖动文件树、编辑区或工具面板的六点手柄，放到边缘分屏，放到中央交换位置。拖动分隔条调整大小。拖动状态栏的手柄或空白处，工具面板会跟随状态栏一起移动。停靠在左右两侧时，标签文字自动竖排。将标签拖到工作区边缘，可停靠为占满整高或整宽的独立面板。拖到面板内部可局部分屏。切换焦点后，分屏中的代码仍保留语法高亮。将标签或六点手柄拖回主标签栏或主编辑区中央即可合并。每次拖放或调整分隔条后，都会按项目保存布局。重新打开扩展标签时，会恢复上次的停靠位置和大小。按 Ctrl+B（macOS 上为 Cmd+B）可切换侧栏。点击编辑器标签栏旁的“还原面板布局”可恢复默认位置。 |
| 代码编辑 | 临时文本标签（Ctrl+N，macOS 为 ⌘N）、撤销／重做、查找替换、快速打开、软换行和 piece tree 文本缓冲 |
| 语言工具 | 增量语法高亮，以及 LSP 补全、诊断、导航、重命名、格式化和代码操作，具体取决于语言服务器能力 |
| 内置终端 | 多 shell 会话，Linux/macOS PTY、Windows ConPTY，Unicode、真彩色和滚屏历史 |
| 调试 | 支持 Go、PHP、Python、Dart、C#、C、C++、Objective-C、Objective-C++、Rust、Zig、Swift 和 Bash，可在 Firefox 中调试 JavaScript 和 TypeScript，也可附加到 Ruby 的 rdbg 进程。本地与 SSH 工作区均支持断点、单步、调用栈、变量和表达式求值 |
| 本地历史 | 在文件树中右键文件或文件夹，选择“查看本地历史”。在 Source Control 中单击一个版本可与当前文件对比，包括尚未保存的编辑。右键选择“恢复此版本”可还原文件。外部工具直接改写文件时不会生成版本。默认记录在 pencode 中保存且不超过 256 KiB 的文件，同一来源在 10 秒内连续保存会合并，每个文件最多保留最近 50 个版本。移动文件或文件夹时，已有历史随之迁移。可在工作区主机的 `settings.json` 中设置 `workbench.localHistory.enabled`、`maxFileSize`（KiB）、`maxFileEntries`、`mergeWindow`（秒）和 `exclude`。这五项都使用 `workbench.localHistory.` 前缀，例如 `"workbench.localHistory.exclude": {"**/dist/**": true}`。 |
| Git | 支持暂存、提交、查看分支与历史、文件比较和三方合并。在 Source Control 中，按住 Ctrl（macOS 上为 Cmd）单击可多选仓库，按住 Shift 单击可选择连续的仓库。每个仓库分别显示文件变更和增删行数。 |
| 远程开发 | 使用系统 OpenSSH 或带 token 的 WebSocket 直连工作区，文件操作、终端、语言服务器和扩展在工作区所在设备运行 |
| 个性化 | 系统字体、VS Code JSON/JSONC 格式颜色主题、文件图标主题和语法 capture 映射 |
| 扩展 | 通过可执行程序提供自定义编辑器、语言服务、字体、主题、图标、按钮、弹窗、菜单和面板 |

调试面板的 **添加启动器 → Go: 远程附加** 或 **DAP: 远程附加** 会在项目的 `.pencode/debug.json` 中添加模板。将 `host` 和 `port` 改为工作区主机可访问的 DAP 服务地址和端口，保存后按 F5。Xdebug 的监听端口等适配器参数写在 `configuration` 中。[远程调试配置示例](debugger/README.md#remote-debugging)

打开**扩展市场**，可以从线上目录或本地目录安装扩展，也可以在「全部」「已安装」「未安装」「可更新」中分别搜索。「全部更新」会更新所有可更新的扩展，包括被搜索条件隐藏的扩展。

默认主题为 Pencode Dark。Pencode 支持部分 VS Code 主题字段，不运行 VS Code 扩展。

编辑器、独立服务端和扩展安装工具在启动时自动读取系统手动 HTTP/HTTPS 代理：Windows 使用系统 Internet 设置（含机器级策略），macOS 使用当前网络代理，Linux 支持 GNOME 代理设置。代理通过环境变量传给扩展和工具进程；已有的 `HTTP_PROXY`、`HTTPS_PROXY` 或 `ALL_PROXY`（含小写形式）优先，`NO_PROXY` 的显式设置也会保留。修改系统代理后需重启对应进程。暂不解析 PAC/WPAD 自动代理脚本；子进程的绕过规则以其自身对 `NO_PROXY` 的支持为准。

文件变化使用系统原生接口：macOS 为 FSEvents，Windows 为递归 `ReadDirectoryChangesW`，Linux 为 inotify。事件进入统一文件服务后分发给编辑器和扩展；历史与待处理路径有界，溢出时显式要求重新校准。

## 开发环境

### 环境要求与当前限制

- Go **1.27.0 或更新版本**。
- 在本仓库旁准备名为 `onix` 的 Onix 源码目录。当前 `go.mod` 使用 `replace github.com/onix-engine/onix => ../onix`。
- Onix 桌面构建所需的平台原生开发库，具体见 Onix 源码中的 `docs/platform/desktop-builds.md`。
- Git 功能需要系统 `git`，SSH 连接需要 OpenSSH `ssh`。在 **设置 → 语言服务器** 和 **设置 → 调试器（DAP）** 中管理工作区工具。Pencode 自动检测工作区主机上的工具，并应用已激活服务器提供的语义高亮。 [语言服务器配置](lsp/README.md#内置语言服务器) · [调试器配置](debugger/README.md#adapter-settings)
- GUI 所在设备需安装可用的文本字体。Pencode 内置 Symbols Nerd Font Mono，为 Shell 提示符图标提供字形回退。
- 在 Linux 上粘贴文件、文件夹或图片时，Wayland 需要 `wl-paste`（由 `wl-clipboard` 提供），X11 需要 `xclip`。Windows 和 macOS 使用原生剪贴板 API。

预期目录布局：

```text
workspace/
├── onix/
└── pencode/
```

准备好 Onix 后，在其同级目录克隆 Pencode 并整理依赖：

```sh
git clone --recurse-submodules git@github.com:pencode-labs/pencode.git
cd pencode
go mod tidy
```

请使用与发布构建一致的 Onix v0.26.2。Pencode 使用 `project.CompiledProject` 和 `piecetree.Snapshot` 类型的 `scene.Text2D.Value`，并通过 `"exitPolicy": "retain"` 在切换启动页和工作区时保留各自的视图状态。在仓库根目录编译 Pencode。

```sh
go build ./...
```

直接用 Go 编译时，搜索会调用 `PATH` 中的 `rg`。通过 Makefile 或发布流程构建桌面程序和服务端时，会按目标平台下载 ripgrep 16.0.0，校验 SHA-256 后嵌入可执行文件。下载缓存位于 Git 忽略的 `internal/ripgrep/bundle/` 目录。

编译安装 `pencode-server` 并重新安装仓库内的扩展后启动 Pencode：

```sh
make run
```

该命令先编译服务端并安装到 `~/.pencode/pencode-server`（Windows 为 `%USERPROFILE%/.pencode/pencode-server.exe`）。随后在每个已检出的扩展目录中构建，使用各自维护的 `go.mod` 和 `go.sum`，并禁用 Go workspace。扩展安装到本机的 `~/.pencode/extensions/<扩展 ID>/`。每个扩展构建成功后，会先删除同 ID 的旧安装目录，再安装新程序、资源和清单。Windows 自动使用 `.exe` 可执行文件并调整安装后的清单入口；Linux 和 macOS 使用原生可执行文件名。源码中的清单保持不变。

可运行 `make install-extensions` 只安装扩展而不启动应用，或使用 `make install-extensions EXTENSIONS_DIR="/path/to/extensions"` 将扩展打包到其他目录。远程工作区的扩展需要在远端安装。

可运行 `make install-server` 仅编译安装本机服务端。离线 SSH 引导所需的服务端可在仓库根目录运行 `go run ./cmd/pencode-build-servers` 构建，默认生成 Linux/macOS 的 amd64、arm64 程序，位于 `resources/servers/<os>-<arch>/pencode-server`。

运行 `make release VERSION=v0.1.0` 构建当前主机平台的原生安装包（版本默认 `dev`，可用 `DIST_DIR` 指定输出目录）。构建复用 Onix 的 release 流程，将编译后的项目及其资源打包为 `catalog.bin` 与 `.dat` 包，再使用 `onix_release` 编译程序。Windows 输出 `dist/pencode-<版本>-windows-<架构>.exe`，macOS 输出 `dist/pencode-<版本>-darwin-<架构>.pkg`，Linux 输出 `dist/pencode-<版本>-linux-<架构>.deb`，每个安装包附带 `.sha256` 校验文件。Windows 使用 Inno Setup 7（可用 `ISCC` 指定编译器），显示安装目录选择页，默认安装到 `%LOCALAPPDATA%\Programs\Pencode`，并注册快捷方式、卸载程序及支持的文本和源码文件的“打开方式”。文件关联仅注册到当前用户，卸载时自动清理，保留原有默认应用。macOS 使用 `productbuild` 将 `Pencode.app` 安装到 `/Applications`。Debian/Ubuntu 使用 `dpkg-deb`，安装到 `/opt/pencode`，提供 `pencode` 命令和应用菜单入口。桌面程序的可执行文件名为 `Pencode`（Windows 为 `Pencode.exe`）。所有安装包包含许可证、图标声明及中英文 README。扩展需另行安装；安装包不包含离线 SSH 服务端程序。

可使用 `pencode [--] <文件或目录> ...` 打开本地文件或文件夹。文件以固定标签页在当前项目中打开，包括项目目录外的文件。未打开项目时，窗口只显示文件标签页。本地路径不能与远程连接参数同时使用。也可以将文件或文件夹拖到启动页或编辑器中打开，重复打开会保留标签页中的未保存内容；在桌面端，将本地文件拖到远程会话的编辑器中会另开本地窗口。原生安装包会将 Pencode 注册到 Windows、macOS、Linux 的“打开方式”中，并保留现有默认应用。macOS 支持 Finder 在首次启动和程序已运行时发送的文档打开事件。

可以把系统文件管理器中的文件或文件夹直接拖入文件树。本地项目会复制文件，远程项目会分块上传，浏览器端也支持拖入。目标是鼠标所在的文件夹，指向文件时则使用它的上级目录。空白处代表项目根目录。遇到同名项时，Pencode 会先询问是否覆盖。在本地项目中，还可以从系统文件管理器复制后，在文件树中右键选择**粘贴**，或单击空白处选中根目录后用快捷键粘贴。

推送 `v*` tag 会触发[发布工作流](.github/workflows/release.yml)，分别构建 Linux、Windows、macOS 的 amd64 和 arm64 版本，校验后将六个原生安装包、六个独立服务端程序、浏览器 WASM ZIP 及 `SHA256SUMS` 上传到 GitHub Release。服务端附件名为 `pencode-server-<版本>-<系统>-<架构>`（Windows 附带 `.exe`），使用 `CGO_ENABLED=0` 编译，可单独下载并部署到远程主机。发布工作流默认使用固定的 Onix 提交。可将仓库的 Actions 变量 `ONIX_REF` 设为支持上述项目和场景接口的提交。推送到 `main` 或手动构建分支时，也会生成可下载的构建产物。构建依赖 Onix 文档列出的原生开发库；Windows 使用 MinGW-w64（LLVM MinGW 支持 arm64）。macOS 应用使用临时签名，尚未配置 Developer ID 签名和公证。

[官网网页版](https://pencode-labs.github.io/pencode/)会自动部署 `main` 当前提交的成功浏览器构建，包括指向同一提交的 `v*` 标签构建。使用官网网页版时，通过 `wss://` 连接 Pencode 工作区服务器。

安装 `brotli` 和当前主机的编译依赖后，运行 `make release-wasm VERSION=v0.1.0` 构建浏览器版本。GitHub Actions 发布工作流使用同一命令，并发布 `pencode-<版本>-web-wasm.zip`。ZIP 和 SHA-256 文件默认输出到 `dist/`。ZIP 包含 `index.html`、配套的 Go 运行时、WASM、Onix 资源和 Noto Sans Mono CJK SC 字体及其许可证。解包后通过 HTTP 或 HTTPS 托管整个目录，并为 `.wasm` 使用 `application/wasm`。浏览器从同一站点加载字体，无需字体授权或访问外网。本地预览可运行 `python3 -m http.server 8000 --bind 127.0.0.1 --directory dist/web`，再访问 `http://127.0.0.1:8000/`。

设置 → 关于通过一个按钮完成更新操作：初始显示“检查更新”，发现新版本后变为“下载更新”，下载没有总时限，可随时点击“取消下载”，之后可直接重新下载。下载时显示进度条、百分比和已下载大小；服务器未提供总大小时仅显示已下载大小。校验通过后，点击“立即安装”启动安装流程。程序读取 GitHub tag 对应的 Release，按本机系统与架构选择原生安装包，校验 SHA-256 后暂存到临时目录。更新时，各窗口会先提示保存未保存的文件。编辑器退出后，由辅助进程运行系统安装程序并重新启动 Pencode，取消安装或安装失败时也会尝试启动已安装的编辑器。Windows 更新沿用原安装路径；macOS 打开 Installer；Debian/Ubuntu 通过 `pkexec` 与 `apt-get` 请求系统授权安装。软件注册和卸载信息由原生安装程序维护。正式版跳过预发行版。更新检测要求安装目录中包含 `pencode-version`；现有压缩包发行版需手动安装一次新版安装包以切换更新流程。

WebSocket 直连时，先在远端启动服务：

```sh
pencode-server --listen 0.0.0.0:8080 --token 'your-secret-token'
```

然后在「远程管理 → 添加」选择「WebSocket 直连」，填写 `ws://服务器地址:8080/ws` 和相同的 token（显示名称可选）。保存后从连接菜单连接，再选择远程项目目录。客户端也支持通过 TLS 反向代理提供的 `wss://` 地址。

桌面端使用 AES-256-GCM 加密保存的 WebSocket 和 TCP 令牌。每个用户的密钥单独保存在用户配置目录的 `pencode/credentials/` 中。加密覆盖连接配置、最近项目、窗口恢复和桌面监听令牌。旧连接配置中的明文令牌需要在连接设置中重新输入。原先使用明文令牌的桌面监听器需要重新启用，并将新令牌复制到客户端。

`--listen` 模式必须指定非空 token。桌面端通过 HTTP `Authorization: Bearer` 请求头提交。浏览器版需要支持浏览器认证的新版 `pencode-server`，由它通过 WebSocket 子协议校验令牌，并支持跨源连接。使用反向代理时需转发 WebSocket Upgrade 和 `Sec-WebSocket-Protocol` 请求头。通过 HTTPS 打开编辑器时，请连接 `wss://` 地址。省略 `--listen` 时，服务端使用标准输入输出。

浏览器版通过 Onix 的 IndexedDB 虚拟文件系统按站点来源保存编辑器设置、最近项目、项目状态和加密后的连接配置。首次保存连接时设置口令，重新打开页面后需输入口令解锁。Pencode 使用 PBKDF2 从口令派生 AES-256-GCM 密钥，普通 HTTP 页面也能保存和解锁。

正式版本可在 **设置 → 关于 → pprof 模式** 中开启记录，重启后生效；开发版本默认开启。持续记录 CPU、Go 堆、进程／系统内存与可用的 GPU 指标，保存到 `~/.pencode/profiles/`。使用 `PENCODE_DEBUG=0` 关闭，或用 `PENCODE_PROFILE_DIR` 指定目录。采样、留存和 pprof 分析方法见[持续性能记录](docs/profiling.zh-CN.md)。

### 验证独立包

在 Pencode 仓库根目录执行：

```sh
go test -p 1 ./protocol ./peb ./lsp ./transport ./terminal
```

这些检查只覆盖对应包，不能代表完整应用已经通过构建或各平台运行验证。执行 `go test -p 1 ./...` 可覆盖主模块中的工作台及其他所有包。扩展使用独立模块，需单独测试：

```sh
git submodule foreach 'go test ./...'
```

## 架构

```text
桌面工作台（Onix）
        │
        │ CS v9：本地子进程管道、SSH stdin/stdout 或 WebSocket
        ▼
Pencode 服务端
        ├── 文件、文档、索引与语法解析
        ├── Git 与终端进程
        ├── 语言服务器（LSP）
        └── 扩展进程（peb v20）
```

GUI 管理交互文本缓冲、撤销历史、布局与渲染；服务端管理文件系统、索引、语法解析、Git、PTY、语言服务器和扩展进程。本地会话启动子服务进程，SSH 会话通过加密字节流使用同一协议，无需开放服务端端口。WebSocket 会话通过带 token 校验的 `/ws` 端点使用同一协议。

远程工作时，设置与扩展属于工作区所在设备，系统字体来自 GUI 所在设备。重连会保留 GUI 中的未保存文本并检查外部变更，不会自动重放保存、Git 写入或终端输入。

| 目录 | 职责 |
| --- | --- |
| `workbench/` | 编辑器界面、文档交互、主题与面板 |
| `client/`、`protocol/` | 类型化客户端服务与 CS 通信协议 |
| `server/` | 工作区服务与进程管理 |
| `transport/`、`remote/`、`connection/` | 本地传输、SSH、WebSocket 与连接生命周期 |
| `terminal/`、`lsp/`、`peb/` | 终端模拟器、LSP 支持和扩展协议／SDK |
| `extensions/` | 扩展宿主集成与示例扩展子模块 |
| `resources/` | 应用配置、场景、界面资源与图标 |
| `cmd/` | 独立服务端与服务端产物构建助手 |

## 扩展

扩展是原生可执行程序或由 TypeScript 编译的 JavaScript，通过 stdin/stdout 上的二进制协议 **peb v20** 与服务端通信，同一项目的工作台 action 与文档视图复用该扩展的进程。关闭视图会释放会话，关闭项目、断开连接或撤销扩展会回收进程。扩展以服务端用户权限运行，远程工作区的扩展也在远端执行。

**Output → extensions** 汇总当前窗口内各扩展注册和运行期间的 stderr，每行以 `[扩展 ID]` 开头。扩展退出后仍可查看最近 64 KiB 的输出。日志保存在窗口内存中，排查崩溃时请在关闭窗口前复制。

可从各扩展的 Release 下载预编译包，直接解压到工作区服务端的 `~/.pencode/extensions/` 目录，重启 Pencode 即可加载。包格式、多平台支持和下载链接见[扩展发布说明](extensions/README.md)。

扩展安装在服务端的 `~/.pencode/extensions/<扩展 ID>/`，包含可执行文件和 `resources/extension.json` 清单。可通过扩展管理器的本地目录安装流程注册扩展。

仓库包含以下扩展，各扩展目录提供对应许可证和构建说明：

- [Docker 管理器](https://github.com/pencode-labs/docker)：从右上角管理容器列表，启动、停止、重启容器并查看自动刷新的日志。
- [Office Viewer](extensions/office-viewer/README.md)：TypeScript 插件，本地只读预览 Word `.docx`、Excel `.xlsx`、CSV `.csv` 和 PowerPoint `.pptx`。
- [Markdown 预览](https://github.com/pencode-labs/markdown-preview)：只读预览，支持与宿主源码编辑器双栏显示。
- [Material 文件图标](https://github.com/pencode-labs/material-icons)：文件图标主题。
- [扩展 UI](https://github.com/pencode-labs/ui-demo)：工作台按钮、弹窗、菜单、浮窗与面板。

已有检出可运行 `git submodule update --init --recursive` 初始化子模块。Go 扩展使用独立 Go 模块，TS 扩展使用独立 npm 包，各目录提供构建说明。例如，在主仓库根目录构建 Docker 扩展：

```sh
(cd extensions/docker && go build -o bin/docker .)
```

当前扩展协议为 peb v20（CS v29），旧扩展需要使用当前 SDK 重新构建。

JavaScript 入口按 `.js`、`.mjs`、`.cjs` 后缀识别，自动使用工作区主机 PATH 中的 Node.js，没有时使用 Bun。运行时不调用包管理器；TS 需要先编译并打包依赖。参见 [TS SDK](peb/ts/README.md)。`make install-extensions` 使用 npm（没有时使用 Bun）按锁文件安装构建依赖、运行 build，并安装输出目录、资源和 package.json；`.js` 的 ESM/CJS 类型随 package.json 保留，各平台入口不添加 `.exe`。

## 文档

| 文档 | 内容 | 语言 |
| --- | --- | --- |
| [CS 协议](protocol/README.md) | 帧格式、请求、预算与生命周期 | 中文 |
| [扩展协议与 SDK](peb/README.md) | 扩展贡献、编辑器、按钮与 UI | 中文 |
| [LSP 支持](lsp/README.md) | 语言服务实现与开发说明 | 中文 |
| [调试系统](debugger/README.md) | Go 快速启动、项目调试配置与架构 | English |
| [历史实现说明](docs/implementation-notes.zh-CN.md) | 编辑器行为、主题、SSH、设计决策和迁移前的验证记录 | 中文 |

历史说明保留了原 Onix 仓库布局下的命令。当前目录结构与构建限制以本首页为准。欢迎协助翻译深入的技术指南。

## 参与贡献

欢迎提交 Issue 和 Pull Request。适合入手的方向包括：完成独立模块迁移、完善构建与平台文档、修复编辑行为、补充测试，以及翻译技术指南。

报告问题时，请提供操作系统与架构、Go 版本、Pencode 和 Onix 的提交版本、复现步骤及 Output 面板中的相关诊断。SSH 问题请补充远端系统，以及本地是否也能复现。提交日志前请移除凭据与私有项目数据。

保持修改范围聚焦，执行涉及包的检查，并在 PR 中说明验证结果和限制。较大的协议或架构变更，请先通过 Issue 讨论。

## 许可证与致谢

Pencode 使用 [MIT 许可证](LICENSE)。

桌面平台标志来自 Devicon。[Devicon 许可证](docs/images/platforms/LICENSE-DEVICON.txt)

Pencode 使用 Onix 内置的词法分析器为编辑器提供语法高亮。随仓库分发的第三方资源保留各自许可证，包括 [Codicons](resources/workbench/assets/icons/CODICONS-LICENSE.txt)、[Lucide](resources/workbench/assets/icons/LUCIDE-LICENSE.txt)、[Symbols Nerd Font Mono](workbench/fonts/NERD-FONTS-LICENSE.txt) 和 [Material 文件图标](extensions/material-icons/resources/LICENSE.txt)。再分发这些资源时，请保留对应声明。
