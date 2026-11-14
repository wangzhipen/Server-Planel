# Windows 客户端支持范围（计划 C13）

## 支持的平台

| 项目 | 支持 | 说明 |
|---|---|---|
| 系统 | Windows 10 1809（17763）及以上、Windows 11 | 家庭版、专业版、企业版、教育版都支持；LTSC 需要另装 WebView2 |
| 架构 | **x64** | 只发布 x64 一个程序（`ServerPanel.exe`，GOARCH=amd64） |
| ARM64 | 未承诺，列为实测项 | 在 ARM64 版 Windows 11 上，x64 程序会以模拟方式运行。界面、终端和文件预计可用，但没有实测过；虚拟机实验室用的是 x64 版 QEMU，在模拟下预计只能用纯软件模式（TCG），会很慢，同样没有实测 |
| 32 位（x86） | 不支持 | |
| Windows Server | 不承诺 | 2019/2022 装有 WebView2 时能运行，但不在测试范围内 |
| 运行组件 | Microsoft Edge WebView2 Runtime | Windows 11 自带；缺少时客户端会提示，并打开下载页 |
| 安装方式 | 按用户安装，不需要管理员 | 装到 `%LOCALAPPDATA%\Programs\ServerPanel`。支持静默安装（`--install --quiet`）；MSI 是可选草稿，见 `packaging/README.md` |
| 显示 | 100%–200% 缩放、多显示器、插拔显示器 | 窗口会被放回现有的屏幕（C11） |
| 无障碍 | 键盘操作、读屏标签、Windows 对比度主题 | 详见 C15 |
| 面板版本 | 与客户端同一次发布的面板 | 面板可以通过 `/desktop/compat.json` 声明最低客户端版本，低于它时客户端自动更新（C3） |

## 不在范围内

- macOS 和 Linux 桌面客户端。这两个平台用浏览器访问面板。
- 单独的 ARM64 原生版本。只有出现明确需求，并在 ARM64 设备上实测之后才考虑。
- 在 Windows Server 上把客户端当作服务运行。

## ARM64 实测项（待你实测）

在一台 ARM64 版 Windows 11 设备（如 Surface Pro X 或骁龙 X 笔记本）上测以下各项：

1. 安装、启动、登录面板。
2. 打开终端、文件、远程桌面（mstsc）和监控页。
3. 测托盘、开机启动、协议链接（`serverpanel://`）和自动更新。
4. 打开虚拟机实验室，创建一台虚拟机。记录能否启动、用的是哪种加速（WHPX 或 TCG）、开机要多久；出错时应有明确提示，不能崩溃。
5. 记录启动时间和空闲内存，和 x64 的数据对比。

结果填进 `docs/acceptance/2026-11-15-desktop-reliability.md` 的 ARM64 一行。
