# V8 全面板二级体验、动态软件市场与 AI 自动化验收

日期：2026-09-09
分支：`feature/v8-final-hardening`
基线：`bcb77a0c395840a2b4032404419a388b2a956d76`

本轮按 V8 现有实现执行代码审查、契约生成、跨层测试和真实浏览器抽样验收。没有把历史文档或旧版本验收记录当作本轮证据；本报告只记录本轮实际变更和验证结果。

## 本轮完成的修复

1. 新增 `GET /api/v8/hosts/{hostId}/workspace` 聚合上下文。Handler 先执行用户/主机授权，再组合主机、Agent、系统、软件、服务、连接状态、平台和权限信息；大型历史、文件、容器列表仍由原模块接口负责，避免工作区入口被大响应拖慢。
2. 将聚合接口接入生成式 V8 Client、TypeScript 类型、Manifest 和 Gateway 权限表。软件兼容性新增 `GET /api/v8/software/compatibility`，同样经过 `host-access` 策略和服务层授权。
3. 新增软件平台归一化及版本解析域服务。识别 Linux 发行版、发行版版本、架构和包管理器；未知系统/架构不会默认按 Linux/amd64 放行；Windows 和未识别平台返回不可用，而不是假成功。`OSVersions`、`SupportedOS`、`SupportedArch` 会参与筛选。
4. AI 软件工具 `software.plan/install/upgrade/uninstall/versions` 统一调用目录版本解析。`latest/recommended` 只能解析到目录已发布版本；目录没有 stable/LTS 通道元数据时明确拒绝 stable/LTS，避免把策略名称当作真实能力。
5. 前端主机工作区使用带缓存、去重、AbortSignal 和旧响应保护的 `useV8Query`；路由壳先渲染，远程能力结果随后补齐。软件页面使用同一工作区上下文和兼容性接口，并确保默认版本一定来自当前主机发布的版本列表。
6. 新增 `useV8Mutation` 作为取消和旧结果保护的共享入口，保留现有生成式客户端和任务轮询能力，没有引入 V4/V7 请求。

## 全模块覆盖表

| 模块 | 代码链路核对 | 本轮验证 |
| --- | --- | --- |
| 仪表盘 | React → V8 Client → Gateway → dashboard service/repository | Go 全量、前端 typecheck/test；本轮未在浏览器执行业务写操作 |
| 主机与凭据 | hosts 页面 → typed V8 hosts → host service/access → SQLite/SSH/Agent | Host handler workspace 单测、Go 全量；浏览器主机列表和工作区壳层 |
| 工作区概览/监控 | workspace 聚合 → agent capability/monitoring | 聚合接口单测、集成门禁；浏览器切换主机、不可用状态反馈 |
| 终端/文件/传输 | V8 WebSocket/文件 URL → gateway → direct/agent access | V8-only/契约门禁、Go 全量；本轮未在离线本机执行破坏性文件操作 |
| 服务/进程/端口/网络/定时任务 | 页面 → V8 operation/service → SSH/Agent | Go 全量和契约路由检查；本轮未重复远端写操作 |
| 软件市场 | catalog + workspace + compatibility → software service → preflight/task executor | 平台/版本单测、MCP 单测、浏览器软件页和失败反馈 |
| Docker/Compose | V8 Docker handler/service → Agent/SSH | Go 全量、Gateway/契约检查；本轮未启动真实容器 |
| 网站/Nginx | V8 website/deployment handlers → deployment service/task | Go 全量；本轮未部署真实站点 |
| 数据库及用户 | V8 database/user handlers → service/repository | Go 全量；本轮未删除或恢复真实数据库 |
| 备份恢复 | V8 backup routes → backupcenter/taskcenter → storage | Go 全量和契约检查；恢复/回滚未在本轮执行 |
| 应用中心 | V8 app routes → appcenter/deployment/taskcenter | Go 全量；本轮未安装真实应用 |
| AI | 全局浮窗 → V8 AI Client/stream → AI service/provider/MCP | 浏览器保持 `/app/software` 原路由，显示页面上下文，可缩小/恢复；AI 写操作未调用真实 Provider |
| 任务/审计/通知 | V8 task/audit/notification handlers → SQLite/WS | Go 全量、race、前端测试；未逐页面执行所有通知操作 |
| 插件/MCP | V8 MCP contract/tools → permission/confirmation → service | MCP 单测、Go 全量、contract gate；未安装外部插件 |
| 用户、权限、设置 | V8 user/settings handlers → auth/access/repository | Go 全量；浏览器使用临时管理员登录过测试面板 |

## 浏览器证据

测试面板：`http://127.0.0.1:18084`，使用隔离数据库和临时测试管理员。

- `/app/hosts`：页面壳和主机列表可加载。
- `/app/hosts/{hostId}/overview`：切换后 URL 和二级导航立即出现；远程 Agent/SSH 不可用时显示“当前主机不可访问”并清除主机上下文，没有伪造在线数据。
- `/app/software`：软件目录、主机选择、任务表和不可用提示可见；直连 SSH 不可用时安装按钮保持禁用并给出原因。
- 全局 AI 浮窗：点击后 URL 保持 `/app/software`，上下文栏显示当前页面，消息区、输入区和 Provider/模型信息可见；缩小后入口保留，恢复后会话内容保留。

## 门禁结果

| 门禁 | 结果 |
| --- | --- |
| 受影响 Go 包：`internal/software`、`internal/mcp`、`internal/api` | 已执行通过 |
| `npm run typecheck` | 已执行通过 |
| `npm test -- --run` | 已执行通过，22 个文件 / 65 个测试 |
| `npm run build` | 已执行通过；仍有单个约 1.2 MB chunk 警告 |
| `npm run build:panel`、`npm run assets:check` | 已执行通过 |
| `scripts/v8-gates.ps1 -Gate integration` | 已执行通过：Go test/vet/build、前端检查、契约和资源门禁全部通过 |
| `go test ./... -count=1` | 已执行通过 |
| `CGO_ENABLED=1 go test -race -p 1 ./... -count=1` | 已执行通过 |
| `go run ./cmd/contractgate` | 已执行通过，契约哈希 `481452f4b47a1309b7a29a44a2a628f135fee647bdbf7345634589687b90b0ee` |
| `go run ./cmd/v8onlygate` | 已执行通过 |
| `git diff --check` | 已执行通过 |
| Provider key pattern scan (`sk-` 长键) | 已执行通过，未发现匹配 |

## 未执行与剩余风险

- 本轮启动的本地隔离面板无法建立远程 Agent/SSH 通道，因此没有把安装、升级、卸载、删除、备份恢复和回滚写操作标记为通过。此前远程主机验收证据保留在 [`docs/v8-real-remote-acceptance-2026-09-09.md`](./v8-real-remote-acceptance-2026-09-09.md)，不替代本轮新接口的远端证据。
- 平台解析目前使用已授权主机保存的 OS 字段；Agent 实时 `/etc/os-release`、包管理器和 CPU 探测仍是后续增强项。未知平台现在会保守返回不可用，不会假成功。
- `useV8Query` 已用于工作区和软件页，但全量页面尚未统一迁移；已有页面仍使用 `useAsync`。传输复用、所有模块的 SSE 背压和全局 HostConnectionManager 还没有在本轮重写。
- 没有执行 10/100/500 主机规模基准，也没有人为控制 Provider 首字延迟进行 AI 流式基准；本轮验证的是等待态、上下文和浮窗生命周期，不承诺不可控的上游固定耗时。
- 工作区仍保留历史构建目录和未跟踪验收产物。按照仓库规则没有执行物理删除或清理命令；这些文件未纳入本次提交。

本报告对应的代码变更在完成最终门禁后提交到 `feature/v8-final-hardening`，不合并、不打标签、不部署生产。
