# 客户端正式分发（计划 C2）

这里放正式分发要用的配置。有两项要你提供：**代码签名证书**（第 2 节）和**更新源地址**（第 1 节，可选）。

## 1. 更新源

客户端按下面的顺序决定从哪里取更新：

1. 本机 `config.json` 里的 `updateSource`。给企业内网镜像用，正常不需要设置。
2. 构建时写入的默认更新源。构建前设置环境变量 `SERVER_PANEL_UPDATE_SOURCE=https://…`，`desktop/build.sh` 和 `deploy/build-release.sh` 会把它写进程序（`main.DefaultUpdateSource`）。
3. 以上都没有时，用当前连接的面板，也就是现在的做法。

对更新源的要求：

- 只接受 HTTPS 地址，不能带查询参数；不符合的会被忽略，退回面板。
- 地址下要和面板一样提供以下文件：
  - `/desktop/update.json`
  - `/desktop/update-beta.json`（可选）
  - `/desktop/changelog.json`
  - `/desktop/ServerPanel.exe`
- 下载的文件仍然用更新密钥验签。更新源本身被篡改也装不进去。

面板对客户端的最低版本要求（`/desktop/compat.json`）始终从面板读取，不从更新源读取。

**待你提供**：正式更新源地址。拿到后在仓库变量里设置 `DESKTOP_UPDATE_SOURCE`（手工构建时是环境变量 `SERVER_PANEL_UPDATE_SOURCE`），下一次部署就会写进客户端。

## 2. 代码签名

不签名时 Windows SmartScreen 显示「未知发布者」。正式分发要买一张 **Authenticode 代码签名证书**：

- **OV 代码签名证书**（组织验证）：价格较低，签名正确，但 SmartScreen 要等下载量积累出信誉后才不再提示。
- **EV 代码签名证书**（扩展验证）：更贵，SmartScreen 信誉基本立即生效。注意 2023 年起 EV 和新签发的 OV 证书大多只发在硬件令牌或云签名服务上，**拿不到 .pfx 文件**；下面的 CI 签名要的是 `.pfx`，买之前向 CA 确认能导出 `.pfx`，或者改用 CA 的云签名服务（那时要另外接入）。
- 证书主体要用你公司（或个人）的正式名称，这就是安装时显示的发布者。

拿到 `.pfx` 后，在 GitHub 仓库 **Settings → Secrets and variables → Actions** 添加：

| Secret | 内容 |
| --- | --- |
| `WINDOWS_CODESIGN_PFX` | `base64 -w0 证书.pfx` 的输出 |
| `WINDOWS_CODESIGN_PASSWORD` | `.pfx` 的密码 |
| `DESKTOP_UPDATE_KEY` | 客户端更新签名密钥（发布机上 `~/.server-panel/desktop-update.key` 的内容）。没有它发布包里不带客户端 |

之后每次部署，CI 用 osslsigncode 给 `ServerPanel.exe` 加 Authenticode 签名（带时间戳），再用更新密钥签更新清单。在 Windows 发布机上手工构建时，仍可把证书导入「当前用户 → 个人」证书存储，再设置 `SERVER_PANEL_SIGN_THUMBPRINT=<证书指纹>`。

## 3. winget 清单（`winget/`）

- 三个文件（version、installer、defaultLocale）按 winget 清单 1.6 格式书写，按用户安装，静默参数是 `--install --quiet`，依赖 WebView2 Runtime。
- 每次部署带客户端时，CI 用 `deploy/ci/winget-manifests.py` 按这次的客户端版本生成一份填好 `PackageVersion`、`InstallerUrl`（更新源或 `PANEL_PUBLIC_URL` 下的 `/desktop/ServerPanel.exe`）和 `InstallerSha256` 的清单，作为 Actions 运行记录里的 `winget-<版本>` 附件保留 30 天。
- 提交前先在本机运行 `winget validate --manifest <目录>` 和 `winget install --manifest <目录>` 验证，然后向 microsoft/winget-pkgs 提交 PR。提交是公开的，需要你的 GitHub 账号，由你决定；`InstallerUrl` 必须是公网能下载的 https 地址。

## 4. 可选 MSI（`msi/ServerPanel.wxs`）

- 这是给要用组策略或 Intune 分发的组织准备的。MSI 只装入 `ServerPanel.exe`，装好后调用 `ServerPanel.exe --install --quiet`，卸载时调用 `--uninstall --quiet`（保留设置和虚拟机）。所以无论用 exe 还是 MSI，安装走的都是同一条路径。
- 构建命令：
  1. 先安装 WiX Toolset v4 或更高版本。
  2. 在本目录运行 `wix build ServerPanel.wxs -arch x64`。
- WiX 没有装在发布机上，所以 MSI **没有进 CI，也没有实际构建过**。需要时先装 WiX 并实测安装、升级、卸载三条路径。

## 5. 离线 WebView2 随包打包（Windows 无网环境）

- 构建发布包前，若将微软官方离线安装包放至 `build/cache/webview2/MicrosoftEdgeWebView2RuntimeInstallerX64.exe`（或设置环境变量 `WEBVIEW2_OFFLINE_INSTALLER`），`deploy/build-desktop-client.sh` 会自动将其一并打入 `ServerPanel-offline.zip`。
- 解压后双击 `ServerPanel.exe`，原生安装向导会自动检测同级目录的离线 WebView2 安装包并一键静默安装，无需连接公网。

## 6. macOS 分发与 Homebrew Cask（`homebrew/`）

> 注意：目前**还没有 macOS 客户端程序**。`desktop/` 只能编译出 Windows 版，下面的脚本只负责把现成的 `ServerPanel-darwin-<arch>` 打包，找不到时会跳过。要出 macOS 版，得先另做一个 macOS 客户端；在那之前 Mac 上用浏览器访问面板（见 `docs/desktop-support-scope.md`）。

- `packaging/homebrew/server-panel.rb` 为 Homebrew Cask 模板（同时支持 Apple Silicon `arm64` 与 Intel `amd64`）。
- 在 macOS 构建机运行 `DESKTOP_VERSION=2.8.441 OUT_DIR=build/macos bash deploy/build-macos-client.sh`，可打包 `.app` / `.dmg`（支持 `MACOS_CODESIGN_IDENTITY` 代码签名），并通过 `deploy/ci/homebrew-cask.py` 自动生成填好版本号与 SHA-256 的 `server-panel.rb`。

## 7. 支持范围

见 `docs/desktop-support-scope.md`：Windows x64 为正式发布目标，ARM64 与 macOS 列为实测与持续适配项。
