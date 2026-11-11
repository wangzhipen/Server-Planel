# V8 V1.0 产品调整实施与验收（2026-09-13）

项目：`D:\1\qoder-main-finalization`  
分支：`feature/v8-secure-remote-connectivity`  
基线：`17a5b9707c620c7524b9f65eca275c54602fa725`  
生产环境：未访问、未修改、未发布。

## 本轮结论

本轮按 PRD/PDR review 将 V8 的产品信息架构收敛为六项主导航，并保留所有底层 V8 路由和能力作为直接链接/主机工作区入口。前端、生成式 V8 Client、Gateway、服务层和 SQLite/Agent 的既有链路未被绕过。安装、远程桌面、通知和全局 AI 的页面反馈均使用真实接口状态；没有执行破坏性安装、删除、卸载或恢复。

## 已修复问题

| 编号 | 严重度 | 根因与影响 | 修改位置 | 验证 |
| --- | --- | --- | --- | --- |
| P-UX-01 | P1 | 远程连接、AI 与扩展占用主导航，产品入口与 PRD 不一致 | `frontend/src/app/routes.ts`、`frontend/src/components/sidebar.tsx` 使用的 `PRIMARY_NAV_KEYS` | 真实浏览器菜单显示六项：总览、主机、应用中心、监控、任务、设置 |
| P-UX-02 | P1 | 主机工作区没有远程桌面统一入口，概览监控入口不明确 | `frontend/src/pages/core-pages.tsx`、`frontend/src/app/app.tsx` | 真实浏览器验证八项工作区入口，概览含 CPU/内存/磁盘/网络/Agent 状态和“查看详细监控” |
| P-UX-03 | P1 | 应用安装向导把主机、预检、配置、资源拆成五步，操作链过长 | `frontend/src/pages/application-center-page.tsx`、中英文 i18n | 真实浏览器显示三步：选择应用 → 选择主机并预检 → 确认安装；高级配置折叠 |
| P-UX-04 | P1 | 远程桌面默认暴露连接细节，紧凑产品面不成立 | `frontend/src/pages/remote-desktop-page.tsx` | 真实浏览器默认只显示状态/连接/重新检查/连接设置；协议、目标、凭据、质量只在设置展开 |
| P-UX-05 | P1 | 普通设置页混入工程入口，AI 页标题暴露 Provider Registry | `frontend/src/pages/core-pages.tsx`、`provider-registry-page.tsx`、i18n | 设置分区改为系统/外观/成员与权限/凭据/AI 服务/通知/安全/高级/关于；高级仅管理员可见，AI 标题改为“AI 服务连接” |
| P-UX-06 | P2 | 通知只有跳转，没有已读反馈；禁用主机被错误推断为离线 | `frontend/src/pages/notifications-page.tsx`、i18n | 已读/未读计数、全部标记已读、跳转前标记已读；不再从 `enabled=false` 推断在线状态 |
| P-UX-07 | P2 | 路由测试仍锁定旧八项导航，导致产品调整无法回归 | `frontend/src/app/routes.test.ts` | 24 个测试文件、71 个测试通过 |

## 架构与职责覆盖

| 模块 | 页面入口 | V8 链路 | 本轮状态 |
| --- | --- | --- | --- |
| 仪表盘 | `/app/` | React → V8 Client → Gateway dashboard → monitor/agent/repository | 代码审查 + 浏览器 PASS |
| 主机与凭据 | `/app/hosts` | React → generated V8 host client → host handler/service → SQLite/SSH/Agent | 代码审查 + 浏览器 PASS（离线态真实呈现） |
| 主机工作区 | `/app/hosts/:id/*` | workspace route → capability resolver → V8 service → Agent/SSH | 八入口 PASS，跨主机上下文由 HostContextReconciler 管理 |
| 软件/容器/Compose | 工作区软件、容器；`/docker`、`/compose` | generated V8 client → service → task center → Agent | 代码审查；未执行破坏性安装 |
| 网站与数据库 | 工作区“网站与数据” | V8 website/database handlers → service/repository | 代码审查 |
| 备份恢复 | 工作区备份、`/backups` | V8 backup client → backup service/store → SQLite/filesystem | 代码审查；未恢复生产数据 |
| 应用中心 | `/app/apps` | template/preflight/install V8 client → appcenter service → task center | 三步向导真实浏览器 PASS |
| 全局 AI | 浮动入口（任意页面） | current route/host context → V8 AI client → AI service/MCP bridge → provider | 浏览器 PASS，点击不跳转 `/ai` |
| 任务/审计/通知 | `/tasks`、`/audit`、`/notifications` | V8 task/alert clients → task center/audit/aggregate | 代码审查；通知已读反馈 PASS |
| 插件/MCP | 设置→高级（管理员） | admin-gated V8 client → plugin/MCP service | 普通用户入口隐藏，服务端权限保持 |
| 用户/权限/设置 | `/users`、`/settings/*` | V8 auth/settings clients → SQLite | 设置 IA PASS，敏感字段不回显 |

## 前端产品表面

- 主导航：`总览 / 主机 / 应用 / 监控 / 任务 / 设置`。
- 主机工作区：`概览 / 终端 / 文件 / 系统 / 容器 / 网站与数据 / 备份 / 远程桌面`。
- 应用安装：3 步；配置、端口、卷和资源在“高级设置”内。
- 远程桌面：默认紧凑状态面；设置展开后才显示协议、LOCAL/LAN、端口、凭据和质量；连接后提供主机、状态、全屏、断开和画布。
- AI：全局悬浮窗保留拖动、缩小、关闭、会话、上下文、流式/停止/复制等能力，当前页面和主机变更会刷新上下文；本轮真实浏览器确认设置页仍显示 `/app/settings/general` 上下文。
- 工程暴露：Provider Registry、Tool Engine、MCP Runtime、Contract Hash、Tool ID 不作为产品导航；MCP/插件/运行时/连接诊断只在管理员“高级”分区。

## 真实浏览器验收

隔离面板：`127.0.0.1:18089`，独立 SQLite 副本 `data/v8-product-adjustment-20260913/panel.db`，未连接生产。

已执行：

1. 登录临时管理员，确认当前主机和离线状态来自真实接口。
2. 打开移动导航，确认仅六项主导航。
3. 主机概览确认五项资源指标和“查看详细监控”入口。
4. 打开 `/hosts/:id/remote-desktop`，确认紧凑远程桌面面和真实离线禁用反馈。
5. 打开应用中心，进入 Nginx 模板，确认三步向导；第二步主机下拉包含两台已授权主机，高级设置默认折叠。
6. 在设置页确认九个产品分区和 AI 服务连接页面。
7. 在设置页点击全局 AI，确认悬浮窗在原 URL 打开，显示“当前页面：设置”和当前主机，不跳转 `/ai`。
8. 重启隔离面板后复核运行时一致性横幅消失，证明候选静态资源与运行时哈希同步。

未执行：真实远程主机安装/卸载/删除/恢复和 VNC 连接。原因是本轮 PRD 只要求产品调整验收，隔离面板中的目标 Agent 离线；没有在生产或不可丢弃资源上执行破坏性动作。

## 门禁结果

已真实执行：

- `powershell -File scripts/v8-gates.ps1 -Gate integration`：PASS（含 Go test/vet/build、目标包 race、前端 typecheck/tests/build、panel build/assets、contract、manifest、V8-only、tunnel/relay）。
- `powershell -File scripts/v8-gates.ps1 -Gate full`：PASS。
  - Go `test ./... -count=1` PASS
  - Go `test -race -p 1 ./... -count=1` PASS
  - Go vet/build PASS
  - 前端 typecheck PASS
  - Vitest：24 files / 71 tests PASS
  - 生产构建、`build:panel`、`assets:check` PASS
  - Contract hash：`6314c2993bb2c55dc61f738b9a17cf94c59fd2ebf80632ce0cd8f89b01efbf8a`
  - V8-only gate PASS
  - sensitive scan PASS
  - tunnel/relay security gate PASS
  - `git diff --check` 待提交前执行

环境阻塞/未执行：

- 生产真实业务变更、生产发布和部署：按本需求明确禁止，未执行。
- 远程主机破坏性安装/卸载/恢复：未执行，避免触碰不可丢弃资源；不是代码门禁阻塞。

## 兼容性与剩余风险

- `/api/v8/*`、`/ws/v8/*`、`/api/v8/runtime` 保持活跃；旧入口和隐藏兼容路由未被删除。
- 本轮仅调整产品入口和前端状态，不改变数据库 schema、V8 Contract 或权限模型。
- 通知“已读”是当前页面会话内的 UI 状态；后端没有独立持久通知 Contract，因此没有伪造跨会话历史。
- 应用安装、删除、恢复仍需在专用隔离 Agent/可丢弃资源上做真实正向与失败路径验收后再进入生产评审。

## 最终状态

`READY_FOR_FINAL_PRODUCT_REVIEW`

生产未改变，未合并 main，未打 tag，未部署。
