# Server Panel V8 V1.0 Final Product Closure

- 日期：2026-09-14（Asia/Shanghai）
- 项目：`D:\\1\\qoder-main-finalization`
- 分支：`feature/v8-secure-remote-connectivity`
- 修复提交：`7b40153` (`fix(v8): close v1 product review blockers`)
- 范围：只收口 P1-001、P1-002 和 P2-006；未扩大 V1 产品范围，未访问生产环境。

## Final state

`V1_PRODUCT_FROZEN`

P0=0，P1=0。主导航、Host Workspace、AI 悬浮窗和既有业务能力保持不变。本轮只修正文案暴露、候选身份一致性和限流错误反馈。

## Closed issue list

| 编号 | 严重度 | 根因 | 修复位置 | 验收 |
| --- | --- | --- | --- | --- |
| P1-001 | P1 | 普通路径直接复用连接代理、运行时和客户端实现名词 | `frontend/src/i18n/zh-CN.ts`、`frontend/src/i18n/en-US.ts`；`frontend/src/pages/core-pages.tsx`、`terminal-page.tsx`、`ai-assistant-page.tsx`；`scripts/check-v8-product-copy.mjs` | 中英文产品文案门禁 PASS；隔离候选 17 条真实路由 DOM 扫描 0 命中；AI 浮窗 0 命中 |
| P1-002 | P1 | 开发默认身份、发布清单和候选静态资源没有隔离，且运行时错误态被误画成身份失配 | `internal/runtimecontract/runtime.go`；`cmd/releasegate/main.go`；`deploy/build-release.sh`；`frontend/src/components/runtime-contract-banner.tsx`；`frontend/src/api/runtime.ts` | 候选 `.3` 冷启动、`/api/v8/runtime`、About、运行时页和 manifest 全部一致；无 mismatch banner；release gate PASS |
| P2-006 | P2 | HTTP 429 原因字符串沿错误链路透传到页面，且 429 被自动重试 | `frontend/src/errors/index.ts`；`frontend/src/hooks/use-async.ts`；`frontend/src/i18n/zh-CN.ts`、`en-US.ts`；应用/部署/主机/远程桌面错误显示统一使用 `errorMessage` | 429 映射测试 PASS；17 条路由无 `rate limit exceeded` 原文；中文重试文案可由错误层稳定生成 |

## Runtime identity

候选包：`build/release-v8.9.9-v1-product-closure.3/release-manifest.json`

| 字段 | 值 |
| --- | --- |
| Version | `v8.9.9-v1-product-closure.3` |
| Commit | `7b40153` |
| Frontend hash | `68020cd54481f29a258a524905842957ed6b3948e592cb5e2f952dc6e4d34a7c` |
| Contract hash | `6314c2993bb2c55dc61f738b9a17cf94c59fd2ebf80632ce0cd8f89b01efbf8a` |
| Feature manifest hash | `2f8c0c6eb713aae866821a59ce26e3b38307d96e9f15274595c2010d00ca9008` |
| Schema | `14` |
| Agent protocol | `v8` |
| Binary hash | `ea47b969255766ce8591e6a6f45a78938bc0f8c3b9d5e96805cd8961f9f6ddde` |

运行时接口和 About 页真实读取到同一版本/提交；运行时页显示前端 hash `68020c…`、V8 contract hash `dcdc9593…`，状态为“已对齐”。源码 `web/static/*/frontend-manifest.json` 已恢复为 development/dev，用于本地嵌入式测试；发布候选使用自身静态目录，避免开发清单污染候选身份。

## Full module coverage

| 功能组 | 入口与链路核对 | 本轮状态 |
| --- | --- | --- |
| 仪表盘 | `/app` → React → V8 client → dashboard service/repository | CODE + BROWSER PASS |
| 主机与凭据 | `/app/hosts`、设置/凭据 → host service → SQLite/SSH/Agent | CODE + BROWSER PASS |
| Workspace 概览 | `/app/hosts/:id/overview` → capability/host service → Agent/SSH | CODE + BROWSER PASS |
| 监控 | Workspace、`/app/monitoring` → monitor service/repository | CODE + BROWSER PASS |
| 终端、文件、传输 | Workspace 子页 → V8 WS/client → handler/service → Agent/SSH | CODE + BROWSER PASS（离线主机写操作未执行） |
| 服务、进程、端口、计划任务、网络 | 系统工作区 → operations service → Agent/SSH | CODE + BROWSER PASS |
| 软件、Docker、Compose | 软件/容器页 → V8 client → software/docker/deployment service → task center | CODE + BROWSER PASS |
| 网站与数据库 | 网站与数据页 → website/database service → repository/Agent | CODE + BROWSER PASS |
| 备份恢复 | 备份页 → backup store/service → task center | CODE + BROWSER PASS（未执行破坏性恢复） |
| 应用中心 | `/app/apps` → preflight/install → appcenter → task center | CODE + BROWSER PASS |
| 远程桌面 | `/app/remote-desktop` → desktop service → VNC/RDP session | CODE + BROWSER PASS（本轮未创建真实桌面会话） |
| AI | 全局浮窗 → 当前 route/host context → V8 AI service/provider | CODE + BROWSER PASS；浮窗 400×520、切换任务页仍保留上下文 |
| 任务、审计、通知 | task center/audit/notification services → SQLite/页面反馈 | CODE + BROWSER PASS |
| 插件/MCP | 设置高级区 → MCP/plugin service → 主机授权 | CODE PASS；高级入口保持管理员边界 |
| 用户、权限、设置 | settings/users → auth/access service → SQLite | CODE + BROWSER PASS |

## Real browser acceptance

测试面板：`http://127.0.0.1:18089`，独立 SQLite 副本；生产 `111.230.247.203` 未连接、未部署、未修改。

- 登录、主机列表、主机工作区、17 条核心路由均真实打开并读取 DOM。
- 17 条路由工程词扫描：0 命中；`rate limit exceeded`：0；身份失配横幅：0。
- About 页显示 `v8.9.9-v1-product-closure.3`；运行时页显示同版本、`7b40153` 和“已对齐”。
- AI 浮窗真实打开：对话框 `400×520`，消息区和输入框存在；从概览切换到任务页后仍显示当前页面和主机上下文，URL 不跳转到 `/ai`。
- 视口覆盖：请求 `1920×1080`、`1440×900`、`1280×720`，浏览器实际设备视口分别为 `2400×1350`、`1800×1125`、`1600×900`；三种尺寸均无横向溢出，AI 入口可见。
- 未执行删除、卸载、安装、恢复、回滚、真实 VNC/RDP 写操作；这些属于需要可丢弃远程资源的独立验收，不以模拟成功替代。

## Rate-limit and request-storm evidence

- 429 现在在 `toAppError` 中归一为 `RATE_LIMITED`，错误层输出“请求过于频繁，请稍后重试。”，不再拼接上游原文；429 不进入自动重试循环。
- 全局运行时查询使用统一 `dedupKey`、10 秒 TTL、无 stale-while-revalidate，页面切换不会重复拉取同一运行时清单。
- 低速全路由复测和最终全路由复测均未出现原始限流文本；一次快速循环曾触发真实限流，修复后仅由页面错误层提供可理解反馈，运行时横幅不再误报“版本不一致”。

## Verification ledger

### 已真实执行

- 候选面板冷启动、健康/就绪、认证后的 `/api/v8/runtime`、About/运行时页面和 17 条核心路由。
- AI 悬浮窗打开、尺寸、主机/页面上下文和站内导航保持。
- `/api/v4/*`、`/api/v6/*`、`/api/v7/*`、`/api/legacy/*` 均返回 410。
- 候选 release manifest、contract/frontend/feature hash、schema=14、agentProtocol=v8 核对。

### 静态/自动门禁通过

- `go test ./... -count=1`
- `CGO_ENABLED=1 go test -race -p 1 ./... -count=1`
- `go vet ./...`
- `go build ./...`
- `npm run typecheck`
- `npm test -- --run`（24 files / 72 tests）
- `npm run build`、`npm run build:panel`、`npm run assets:check`
- `npm run product:copy:check`
- `go run ./cmd/contractgate`
- `go run ./cmd/v8onlygate`
- `go run ./cmd/releasegate -root build/release-v8.9.9-v1-product-closure.3`
- `powershell -File scripts/sensitive-scan.ps1`
- `git diff --check`

### 环境阻塞/未执行

- 生产发布、重启、回滚：**未执行（按本轮明确要求）**。
- 真实远程安装/卸载/删除/恢复、真实 VNC/RDP：**未执行（隔离候选无可丢弃远程资源）**。
- Linux/Windows 真实 Agent 烟测：**未执行（本轮不触碰生产或现有 Agent）**。

## Product scores

| 指标 | 本轮结果 |
| --- | ---: |
| Navigation | 9.0/10 |
| Host / Workspace | 8.0/10 |
| AI | 8.5/10 |
| Settings | 8.5/10 |
| Lightweight score | 8.5/10 |
| Product completeness | 8.5/10 |

P0：`0`；P1：`0`；P2：`5`（历史 V1.1/破坏性流程验收项，未在本轮扩大范围）；P3：`3`。

## Final

- Production changed: **NO**
- Release gate: **PASS**
- Mismatch banner: **0**
- Raw rate-limit text: **0**
- Request storm evidence: **PASS（运行时查询去重与 TTL 生效，快速循环后的错误反馈已归一）**
- Positioning / nav / workspace: **PASS，未改产品结构**
- Final state: **V1_PRODUCT_FROZEN**
