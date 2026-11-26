# V8 纯净源码清理与构建审计记录（2026-09-09）

## 审计范围

- 仓库路径：`D:\1\qoder-main-finalization`
- 分支：`feature/v8-final-hardening`
- 清理基线：`b3a0c93 chore(v8): add source audit and gated build profiles`
- Go 模块路径按设计保留为 `github.com/dapenginfo/server-panel-v4`（仅作为 Go 导入标识，不代表 V4 运行时）。
- 本地未跟踪的 `build/`、`data/`、`panel.exe`、`NUL` 及历史报告文档均按原样保留，未作误删。

在执行物理清理前，已完成全量依赖审计并对所有形似版本的引用逐项分类。历史记录与数据迁移边界均完整保留；可执行 V8 源码根目录下仅包含 V8 控制面、Agent、契约定义、业务服务、仓储层、执行器及 React 前端资源。V8-only 扫描器覆盖 `cmd`、`contracts`、`internal`、`frontend/src`、`frontend/api`、`web/static/generated` 与 `web/static/react`。

## 分类与物理清理结果

| 分类 | 包含内容 | 处理结果 |
| :--- | :--- | :--- |
| `CURRENT_RUNTIME` | `cmd/*`、`contracts`、`internal/*`、`frontend/src`、`frontend/api`、`web/static/react` 及当前生成的 V8 契约/客户端产物 | 保留并通过测试 |
| `MIGRATION_ONLY` | `internal/migration`、Schema 升级代码与测试夹具、显式迁移边界上的兼容解析 | 保留；不暴露任何 HTTP/WS 路由分发 |
| `TEST_FIXTURE` | 迁移测试夹具与 V8-only 门禁标记夹具 | 仅保留在测试/迁移边界内 |
| `HISTORY_ONLY` | 已跟踪的历史文档与 `build/` 下未跟踪的历史归档 | 作为历史归档保留，不参与编译与嵌入 |
| `DEAD_CODE` | 旧 Node `server/` 运行时与测试、顶层 `js/`、旧 CSS/static/vendor 目录、V7.2 冒烟脚本、V7.4 专用测试、废弃应用目录、`core.*` 兼容客户端别名 | 已物理移除 |

`web/static/generated/` 下的当前 V8 契约文件因部署脚本与契约门禁消费需要予以保留；已废弃的 `core.*` 兼容客户端与旧静态客户端不再生成。

## 包数量与构建耗时实测

`go list ./...` 仍会扫描到 `build/` 下未跟踪的历史发布归档与 `data` 目录；受控源码范围已排除这些本地工作区产物。

| 指标 | 清理前 | 清理后 | 实测依据 |
| :--- | ---: | ---: | :--- |
| 原始包总数 | 105 | 103 | `go list ./...` |
| 受控 V8 包数 | 68 | 66 | `cmd/... + contracts + internal/... + web` |
| `go list ./...` | 47.06 s | 47.49 s | 本机实测 |
| `go test ./... -count=1` | 57.42 s | 62.56 s | 本机实测，全量通过 |
| `go build ./...` | 49.11 s | 56.42 s | 本机实测 |
| 竞态检测（Race） | 318.97 s | 254.61 s | `CGO_ENABLED=1 go test -race -p 1 ./... -count=1`，全包通过 |

日常开发与发布门禁统一收口在 `scripts/v8-gates.ps1`：`FAST` 运行受影响 Go 包与 React 类型检查，`INTEGRATION` 增加常规测试/vet/构建与前端校验，`FULL` 执行无缓存全量测试及串行竞态检测。

## V8-only 门禁结论

清理后执行 `go run ./cmd/v8onlygate` 返回 **PASS**。扫描器覆盖所有可交付源码与生成契约目录，忽略注释/测试/迁移/夹具/历史/vendor 目录，并在活跃运行时代码中拦截已退役的 API/WS/Agent 标识。所有已退役传输前缀均统一收敛至单一 V8 退役边界并返回 `HTTP 410 Gone`，`V8Only` 服务端构造路径中不存在任何旧版路由或处理器。

部署脚本现已仅打包 `web/static/react` 与生成的 V8 契约，不再依赖旧版 CSS 或 `/static/js`，发布清单统一声明 Agent 协议为 `v8`。

## 验证状态

- **已真实执行**：定向 Go 单测、`go test ./... -count=1`、`CGO_ENABLED=1 go test -race -p 1 ./... -count=1`、`go vet ./...`、`go build ./...`、前端类型检查/单元测试/生产构建/面板构建/资源校验、`contractgen`、`manifestgen`、`contractgate`（哈希 `1bdf8968ad43ece2b8bc3ff0244ffa02884eda9fe4d095ca853f31d7b05bfc6a`）、`v8onlygate` 以及 Nginx 1.20.1 制品校验。
- **静态核查**：导入引用审计、删除依赖复核、部署脚本审查与嵌入清单一致性校验。
- **门禁结果**：Go 竞态/vet/构建、前端全项校验、契约门禁与 V8-only 门禁在当前工作树全部通过。
- **未执行项**：本轮未在 `192.168.64.125` 上执行破坏性软件生命周期写验收（需独立可丢弃目标与回滚窗口）。
