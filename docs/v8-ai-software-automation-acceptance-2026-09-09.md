# V8 AI Software Automation 验收（2026-09-09）

项目：`D:\\1\\qoder-main-finalization`  
分支：`feature/v8-final-hardening`  
基线：`d7bfc4778984b554456705becf67c5f385e45958`

## 实现结论

Software Catalog 是软件市场和 AI 工具的共同数据源。每个 published entry 现在包含版本、OS/版本范围、架构、安装方式、仓库、依赖、服务、端口、配置/日志路径、detect/install/upgrade/uninstall/start/stop/restart/verify/healthCheck 元数据。`CatalogGate` 在 `cmd/contractgate` 中执行，当前 published 与 AI supported 均为 29/29（100%）。新增软件只需 Catalog 元数据，不需要修改 AI Planner。

AI 只暴露结构化 V8 工具：

- 查询：`software.search`、`software.info`、`software.versions`、`software.detect`、`software.status`、`software.config`、`software.logs`、`software.verify`。
- 变更：`software.install`、`software.upgrade`、`software.start`、`software.stop`、`software.restart`、`software.uninstall`。
- 编排：`software.plan` 返回目录校验后的有序步骤，并在生产服务已配置时调用同一 Software Service Preflight 做 Host/OS/架构/包能力检查；安装/升级/卸载通过 Software Service、Task Center、HostAccessResolver、选定 Direct/Agent Executor 和审计链路。

Gateway 服务端强制管理员、主机授权、`confirm`；卸载及其他 L3 操作额外要求 `strongConfirm`。未知软件、未知版本、越界目标和缺失回调均失败关闭，不会降级成任意 Shell 或假成功。Artifact Resolver 的顺序为 Panel Cache → Trusted Mirror → Official HTTPS，并在执行前校验 SHA-256；Nginx 1.30.1 仅用于通用 source-tarball 验收，不存在 Nginx 专用 AI 分支。

## 代码证据与自动化验证

| 能力 | 代码/验证 | 结果 |
|---|---|---|
| Catalog 单一来源与 100% 覆盖 | `internal/software/catalog.go`, `catalog_gate.go`, `go run ./cmd/contractgate` | PASS，29/29 |
| 通用工具合同 | `internal/mcp/mutations.go`, `registry.go`, `contracts/mcp.yaml` | PASS，生成合同哈希一致 |
| 权限、确认、L3 强确认、审计 | `internal/mcp/registry_test.go` 及 Gateway | PASS |
| Task 生命周期与真实结果 | `internal/mcp/mutations.go`, `internal/software/service.go`, `internal/software/inventory.go` | PASS，执行器支持 inventory 时成功终态必须通过服务器实测安装/版本后置验证；终态失败返回错误且保留任务 |
| 包/制品版本解析 | `internal/software/artifact.go`, `executor.go` | PASS，未知版本、OS/架构、非 HTTPS、错误 SHA 均拒绝 |
| 通用 source-tarball 执行器 | `artifact_executor_test.go`, `agentclient/software_test.go` | PASS，下载、SHA、编译、服务、版本、端口/HTTP 验证；卸载只移除受管资源 |
| 安装→升级→失败→重试→卸载 | `go test ./internal/software -tags=integration -run TestSoftwareFixtureLifecycle -count=1 -v` | PASS，本地 SQLite/filesystem fixture |
| React/AI 状态链路 | Software Service 的 OnCreate/OnUpdate → Task Center；AI 流事件 `plan/tool/verification/task` | 静态检查 PASS；本轮真实 Provider 写操作未执行 |

## 真实验收状态

已真实执行：Nginx 1.30.1 官方地址 HTTP 200 与 SHA-256 `99765000d974896b31ca5882d8c279ce3fe7ef6f5c6f9f0a967ed7fd3407f9cc` 校验；本地可丢弃 fixture 的安装、升级、失败、重试、卸载；软件目录/契约/构建门禁。

未执行：本轮没有在真实远端 `192.168.64.125` 上执行安装、升级、服务启停或卸载，也没有用真实 Provider 触发不可逆 AI 写操作。该主机此前为只读验收主机，且其 CentOS 7 与 Nginx 1.30.1 目录声明的 RHEL 8+ source artifact 不兼容；报告中不将其标记为通过，也不将其伪装成代码故障。

## 失败矩阵

| 场景 | 预期语义 | 验证 |
|---|---|---|
| Unsupported OS/Arch | `ErrArtifactUnsupported`，不创建/不执行任务 | 单测 PASS |
| Unsupported Version | `ErrInvalidVersion`，返回目录支持版本 | 单测 PASS |
| Untrusted URL / SHA mismatch | `ErrArtifactUntrusted`/`ErrArtifactInvalid`，不执行 | 单测 PASS |
| Download/compile/install failure | 任务 failed，保留错误与日志，不报告成功 | fixture/执行器测试 PASS |
| Port conflict | 预检失败并保留端口占用者，不 kill 外部进程 | `artifact_executor_test.go` PASS |
| Service/verification failure | 任务 failed，`verified=false`，允许人工重试；inventory 缺失或版本不符不得记成功 | 代码路径 + fixture + `TestServiceVerifyUsesServerObservedInventory` PASS |

最终的真实跨主机写操作、不同软件类型（Redis、PostgreSQL、Node.js、Docker、监控组件）以及浏览器端 AI 自动执行仍需连接可丢弃目标后执行；当前不输出 `V8 AI SOFTWARE AUTOMATION COMPLETE`。
