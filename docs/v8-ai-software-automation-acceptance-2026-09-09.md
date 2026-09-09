# V8 AI Software Automation 验收（2026-09-09）

项目：`D:\\1\\qoder-main-finalization`  
分支：`feature/v8-final-hardening`  
清理基线：`b3a0c93`

## 实现结论

Software Catalog 是软件市场和 AI 工具的共同数据源。每个 published entry 包含版本、OS/版本范围、架构、安装方式、仓库、依赖、服务、端口、配置/日志路径和 detect/install/upgrade/uninstall/start/stop/restart/verify/healthCheck 元数据。`CatalogGate` 遍历全部条目，校验通用生命周期策略、直接 inventory 包集合及 shell-safe 包名；当前 published 与 AI supported 均为 29/29（100%）。新增软件只需 Catalog 元数据，不需要新增软件专用 AI 分支。

AI 通过结构化 V8 MCP 工具完成查询、计划和生命周期操作：

- 查询：`software.search`、`software.info`、`software.versions`、`software.detect`、`software.status`、`software.config`、`software.logs`、`software.verify`。
- 变更：`software.install`、`software.upgrade`、`software.start`、`software.stop`、`software.restart`、`software.uninstall`。
- 编排：`software.plan` 返回目录校验后的依赖有序步骤，并复用 Software Service 的主机、OS、架构和包能力预检。

服务端强制管理员、主机授权、`confirm`；卸载等 L3 操作额外要求 `strongConfirm`。未知软件/版本、越界目标、缺失回调、非 HTTPS 制品或 SHA-256 不匹配均失败关闭，不会降级到任意 Shell。Artifact Resolver 按 Panel Cache → Trusted Mirror → Official HTTPS 顺序解析并在执行前校验摘要。

## Nginx 1.20.1 制品

- 官方地址：`https://nginx.org/download/nginx-1.20.1.tar.gz`
- SHA-256：`e462e11533d5c30baa05df7652160ff5979591d291736cfa5edb9fd2edb48c49`
- 已在 Catalog、Artifact Resolver、Agent helper、inventory/postcondition 测试中统一为 1.20.1。
- Linux 支持列表覆盖 Debian、Ubuntu、CentOS 7、RHEL/Rocky/AlmaLinux 8/9；不支持架构仍在服务端拒绝。

## 代码与自动化验证

| 能力 | 代码/验证 | 结果 |
|---|---|---|
| Catalog 单一来源与 AI 100% 覆盖 | `internal/software/catalog.go`, `catalog_gate.go`, `go run ./cmd/contractgate` | PASS，29/29 |
| 通用 MCP 合同、权限、确认、审计 | `internal/mcp/mutations.go`, `registry.go`, V8 Gateway | PASS |
| Task Center 生命周期、幂等和失败保留 | `internal/software/service.go`, `inventory.go`, taskcenter tests | PASS |
| Source-tarball 下载、SHA、编译、服务与版本验证 | `internal/software/artifact.go`, `artifact_executor_test.go`, `internal/agentclient/software_test.go` | PASS |
| 安装→升级→失败→重试→卸载 | Software fixture lifecycle tests | PASS，本地 SQLite/filesystem 可丢弃夹具 |
| AI 等待/流式/取消 | AI SSE accepted/provider/context/tool/verification/task 事件与前端状态 | PASS，静态检查及单测 |
| V8 唯一入口 | `go run ./cmd/v8onlygate` | PASS |

## 真实验收状态

已真实执行：官方 Nginx 1.20.1 地址可访问性与 SHA-256 校验；本地可丢弃 fixture 的安装、升级、失败、重试、卸载；目录、合同、manifest、V8-only；全量 Go test、race、vet、build；前端 typecheck、tests、production/panel build 与 assets check。

未执行：在 `192.168.64.125` 上的安装、升级、启停、卸载、恢复，以及 Redis、PostgreSQL/MySQL、Node.js、Docker、node-exporter/Prometheus 的远端写操作；未使用真实 Provider 触发不可逆写操作。该目标的可丢弃性和回滚窗口未在本轮得到证据，因此不标记为通过，也不把外部未执行项伪装成代码故障。

本轮对该地址只读核验了 SSH 连通性、主机标识、运行进程和磁盘状态：主机名为 `web01-64.125`，存在旧 Node `server.js`、`server-panel-v4-agent`、Redis、Docker 和 MySQL，且 `/opt/server-panel/acceptance/v8/DISPOSABLE` 标记不存在。基于这一证据，继续执行安装/卸载会有误伤风险，故保持写验收未执行。

真实 Provider 的最小无写入请求返回 HTTP 403（认证失败分类），未触发 AI 软件工具或远端写操作；详见 [`v8-real-remote-acceptance-2026-09-09.md`](v8-real-remote-acceptance-2026-09-09.md)。

## 失败矩阵

| 场景 | 预期语义 | 验证 |
|---|---|---|
| 不支持 OS/架构/版本 | `ErrArtifactUnsupported` 或 `ErrInvalidVersion`，不创建任务 | 单测 PASS |
| 不可信 URL/SHA | `ErrArtifactUntrusted`/`ErrArtifactInvalid`，不执行 | 单测 PASS |
| 下载/编译/安装失败 | 任务 failed，错误与日志保留 | fixture/执行器测试 PASS |
| 端口冲突 | 预检失败，不终止外部占用者 | 执行器测试 PASS |
| 服务/版本验证失败 | `verified=false`、任务 failed，可人工重试 | Service + inventory tests PASS |
| Provider 超时/断线/取消 | SSE 结束等待、保留已返回内容并释放请求 | AI stream tests PASS |

本轮不输出 `V8 REAL SOFTWARE ACCEPTANCE PASS`，直到远端隔离目标上的真实生命周期证据补齐。Maxwell 插件在当前会话不可调用，记录为 `MAXWELL_UNAVAILABLE`，没有伪造插件审查结果。
