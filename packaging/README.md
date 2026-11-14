# 客户端正式分发（计划 C2）

这里放正式分发要用的草稿。有两项要你提供，目前留空：**代码签名证书**和**更新源地址**。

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

**待你提供**：正式更新源地址。拿到后在发布机上设置 `SERVER_PANEL_UPDATE_SOURCE`，再出一次版本。

## 2. 代码签名

`desktop/tools/codesign.ps1` 现在用本机生成的自签证书签名，所以 SmartScreen 会显示「未知发布者」。

**待你提供**：购买的代码签名证书。把它导入发布机的「当前用户 → 个人」证书存储，然后在构建前设置 `SERVER_PANEL_SIGN_THUMBPRINT=<证书指纹>`。exe、MSI 和 winget 用的安装文件都用同一张证书签名。

## 3. winget 清单草稿（`winget/`）

- 三个文件（version、installer、defaultLocale）按 winget 清单 1.6 格式书写，版本号 1.0.0，按用户安装，静默参数是 `--install --quiet`，依赖 WebView2 Runtime。
- 还要填两项：`InstallerUrl` 填更新源下的 `ServerPanel.exe`，`InstallerSha256` 填该文件的 SHA-256。
- 提交前先在本机运行 `winget validate --manifest packaging/winget` 和 `winget install --manifest packaging/winget` 验证。然后向 microsoft/winget-pkgs 提交 PR。提交需要你的 GitHub 账号，由你决定。

## 4. 可选 MSI（`msi/ServerPanel.wxs`）

- 这是给要用组策略或 Intune 分发的组织准备的。MSI 只装入 `ServerPanel.exe`，装好后调用 `ServerPanel.exe --install --quiet`，卸载时调用 `--uninstall --quiet`（保留设置和虚拟机）。所以无论用 exe 还是 MSI，安装走的都是同一条路径。
- 构建命令：
  1. 先安装 WiX Toolset v4 或更高版本。
  2. 在本目录运行 `wix build ServerPanel.wxs -arch x64`。
- WiX 没有装在发布机上，所以 MSI **没有进 CI，也没有实际构建过**。需要时先装 WiX 并实测安装、升级、卸载三条路径。

## 5. 支持范围

见 `docs/desktop-support-scope.md`：只发布 Windows x64，ARM64 列为实测项。
