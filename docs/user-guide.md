# User Guide (v4.0.0)

Log in at the panel URL with your account. The session lives only in your
browser session cookie; closing the browser ends it.

## Navigation

The top bar shows the current server selector, your login state, and a theme
toggle. The nine tabs are: 服务器 / 终端 / 监控 / 文件 / 上传 / 软件 / 主机操作 /
审计日志 / 设置. Select a server from the top-bar dropdown before using the
host-scoped pages.

## 服务器 (Servers)

Configure a connection (Direct SSH or Agent), test it, and save it to the host
list. The host list shows status and per-host actions: 载入 / 测试 / WebShell /
监控 / 远程桌面 / 删除. Agent hosts show live online/offline status.

## 终端 (Terminal)

A web shell to the selected host (SSH PTY for Direct, agent shell or
PowerShell for agents). Supports multiple sessions, resize, copy, clear,
reconnect, and fullscreen. Ctrl+C is passed through.

## 监控 (Monitoring)

Live gauges (CPU/内存/磁盘/负载/运行时间/进程) and trend charts with ranges
实时/1小时/6小时/24小时/7天, plus an alerts summary.

## 文件 (Files)

Browse, search, upload, download, rename, move, and delete files within the
host's allowed roots. Breadcrumb navigation and multi-select batch actions are
provided.

## 上传 (Upload)

Upload files to the selected host with progress; manage cross-host transfer
tasks (create, watch progress, cancel, resume interrupted transfers).

## 软件 (Software)

Browse the software catalog, run a preflight check, install/uninstall with live
task logs, and view deployed bundles and installed software.

## 主机操作 (Host Operations)

Inspect services, processes, and ports; run controlled service actions
(start/stop/restart/reload) and process termination with confirmation.

## 审计日志 (Audit)

Filterable, paginated audit trail of logins and host actions, with CSV export.

## 设置 (Settings)

Admin-only panel preferences, credentials, AI provider, and security settings,
plus the admin console and logout.

## 远程桌面 (Remote Desktop)

noVNC/RDP viewer for the selected host: connect, fit/actual size, fullscreen,
reconnect, disconnect. VNC on Windows Home; RDP requires Pro/Server.

## AI 助手

Floating assistant for read-only operational analysis. Requires an admin-
configured provider; without one it reports 未配置模型 and fails closed.
