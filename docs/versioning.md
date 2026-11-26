# 版本与命名说明

仓库根目录的 `VERSION` 文件是产品版本号的唯一事实来源。下表其余所有形似版本的标识，要么由 `VERSION` 派生，要么用于记录其他计数，要么属于不随版本发布而变更的内部协议/模块标识。

## 版本标识对照表

| 标识名称 | 示例 | 来源与规则 | 展示位置 |
| :--- | :--- | :--- | :--- |
| **产品版本** | `1.1.0` | 根目录 `VERSION`（语义化版本）。`frontend/package.json` 及其 lock 文件与之保持一致；两者不一致时 CI（`deploy/version_test.go`）会直接失败。 | 登录页、设置 → 系统 → 运行时、`/health` 与 `/api/v8/runtime`（`productVersion`）、桌面客户端「关于」。 |
| **构建序号** `rN` | `r440` | `internal/changelog/changelog.json` 中最新的 `release` 编号。 | 显示在产品版本旁（如 `1.1.0 (r440)`）以及更新日志中。 |
| **构建标识**（`BuildVersion`） | `v1.1.0-bbfefe20-r440` | 格式为 `v<x.y.z>-<提交前8位>-r<N>`，其中 `x.y.z` 为去除预发布后缀的产品版本（如 `1.2.0-rc.1` 对应 `v1.2.0-…`）。GitHub Actions 部署工作流与 `deploy/build-release.sh` 均从 `VERSION` 派生，若 `x.y.z` 不一致发布脚本将拒绝构建。 | `/health`（`version`）、`/api/v8/runtime`（`serverVersion`）、`X-ServerPanel-Version` 响应头、`release-manifest.json`、`/opt/server-panel/releases/` 发布目录、发布归档文件名与 GitHub Release。Agent 上报时还会附加 `+<源码指纹>`（主机 → Agent 升级）。 |
| **桌面客户端版本** | `2.8.440` | `desktop/VERSION`（`<主版本>.<次版本>`）拼接构建序号 `N`。Windows 可执行文件属性（`desktop/app.rc`）携带相同的 `<主版本>.<次版本>`。 | 客户端「关于」窗口及其更新清单文件（`update.json`）。 |
| **数据库 Schema 版本** | `28` | `internal/runtimecontract/runtime.go` 中的 `CurrentSchemaVersion`，仅在发生数据库结构迁移时递增。 | 设置 → 系统 → 运行时、`/health`（`schemaVersion`）、`release-manifest.json`。 |
| **API 路径** `v8` | `/api/v8/…` | `internal/runtimecontract` 中的 `APIVersion` 与 `AgentProtocolVersion`。**属于内部协议标识，并非产品版本号。** | API 与 Agent 隧道路径（`/agent/v8/tunnel`）、运行时元数据中的 `apiVersion`。 |
| **Go 模块路径** `-v4` | `github.com/dapenginfo/server-panel-v4` | `go.mod`。**属于历史遗留的内部导入路径，并非产品版本号。**`PANEL_V4_*` 环境变量及容器内的 `server-panel-v4` 二进制名称同属该时期命名。 | 仅用于 Go 代码导入路径与配置变量名，不面向终端用户展示。 |
| **旧版 Agent 最低版本** | `7.0.1` | `MinAgentVersion`：旧数字版本线的 Agent 必须不低于此版本；新版发布线 Agent（使用构建标识）则按协议版本准入。 | `/api/v8/runtime`（`minAgentVersion`）。 |

> **重要提示**  
> API 路径（`v8`）与 Go 模块路径（`-v4`）永不随版本发布而改名。修改其中任意一项都会破坏所有客户端、Agent 与代码导入，因此即使它们看起来像版本号也保持不变，请勿将其与产品版本做大小比较。

---

## 版本比对规则

- **Agent 准入与升级判断**：控制面接受所有携带构建标识的 Agent（每条消息均附带 `AgentProtocolVersion` 协议版本）。当 Agent 的构建标识与面板一致，或其源码指纹（`+…`）匹配时即视为最新；旧数字版本线的 Agent 需满足不低于 `MinAgentVersion`。
- **桌面客户端比对**：桌面客户端通过 `rN` 构建序号与面板比对，当本地序号更旧时提示更新；客户端自身的更新检查则继续按桌面客户端版本格式比对。
- **构建标识单调递增**：在 `VERSION` 成为唯一来源之前，生产环境已运行 `v1.1.0-…`，因此 `VERSION` 从 `1.1.0` 起步且不允许回退至更低版本（`deploy/version_test.go` 强制校验）。

---

## 发布新版本流程

1. 仅在产品版本号变化时（如 `1.1.1`、`1.2.0-rc.1`、`1.2.0`）修改根目录 `VERSION`，并同步更新 `frontend/package.json` 与 `frontend/package-lock.json`（lock 文件中的两处 `"version"` 字段）。
2. 在 `internal/changelog/changelog.json` 顶部追加新版本条目，其 `release` 字段即为本次构建序号 `rN`。
3. 触发 GitHub Actions 部署工作流（详见 [自动部署说明](deploy-actions.md)），或本地执行 `VERSION=v<x.y.z>-<commit>-r<N> bash deploy/build-release.sh`。两者都会读取 `VERSION` 并注入产品版本与构建标识。

> React 前端构建产物（`web/static/react`）不直接提交至 Git 仓库，而是在发布构建时由 `frontend/` 编译生成并随发布包上传至 GitHub Release；本地构建可执行 `bash scripts/build-bundle.sh`。
