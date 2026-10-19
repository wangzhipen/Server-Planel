# 2026-10-19：数据库凭据、网站备份策略和桌面会话可靠性修复

## 后续开发硬性标准

1. 保持现有面板 UI 框架、Warm stone 风格、字体和布局。修复功能时复用现有组件，不另建视觉体系；UI 变化必须单独说明和验证。
2. 修改或新增功能必须检查关联模块：身份/主机权限、凭据引用、任务状态、备份调度、实时更新和生成契约。不能只让当前按钮成功，而破坏其他模块的正常使用。

本次基于 `68be907` 修复前三项审查问题，未处理 Windows 目录选择、MCP 文案、数据库跨浏览器端口等其余问题。

## 数据库连接：先测试，再保存

原行为：PATCH 已有凭据后才测试数据库；错误密码测试失败时原凭据已被覆盖。

现行为：

- 新增受认证和主机权限保护的 `POST /api/v8/hosts/{hostId}/database/test`。
- 用本次请求的用户名、密码和端口调用原有数据库执行器，动作固定为 `list_databases`，15 秒超时；不创建任务、不写入凭据、不返回命令原文或密码。
- 管理员/运维成员可以在授权主机上测试；只读账号、未授权主机和非法参数被拒绝。
- 前端只有测试成功才保存。管理员更新时保留 `db-<engine>-<hostId>`，维持数据库操作和备份策略已有引用；成员仍使用服务器分配的个人凭据 ID。
- 只有 404（凭据不存在）或既有成员创建流程的 403 才进入创建分支；超时/503 不再被吞掉后当成第二次创建请求。
- 切换主机、切换引擎或卸载页面会取消旧观察；迟到的测试结果不会继续保存凭据或更新新页面。

涉及：`contracts/database.yaml`、生成的契约/模型、`internal/api/database_handler.go`、`internal/web/server.go`、`frontend/src/pages/database-management-page.tsx`。

这是新增兼容接口；原数据库读取、修改、凭据和备份接口保留。新前端与新后端应同一发布包交付；新前端连接旧后端时测试接口返回失败，凭据不会被提前改写。

## 网站定时备份：保留策略 ID

原行为：更新已有策略时先 DELETE，再 POST；创建失败会丢失原计划，有历史归档引用的策略还可能因禁止删除而无法更新。

现行为：已有策略使用原有 PATCH 更新接口，保留 ID、source 和 storage。失败时不删除旧计划；归档、备份中心和调度器继续引用原策略。新建策略仍使用 POST，用户明确停止策略的原确认流程保持原样。

涉及：`frontend/src/pages/website-backup.tsx`，复用 `updateBackupPolicy` 和后端已有保存校验/数据库 UPSERT；没有引入新调度器或更改恢复流程。

## 桌面会话：拒绝非归属查询而不修改原记录

原行为：Get 把不存在、过期和非归属用户合在一条清理分支，非归属查询也会删除原用户记录。

现行为：过期清理由已有 `cleanupExpiredLocked` 负责；归属不匹配只返回 `ErrSessionUnavailable`。原用户的会话 ID、目标及凭据保持不变，原关闭和过期清理行为保留。

涉及：`internal/remote/desktop.go` 及回归测试。桌面详情接口、WebSocket 准入和连接网关继续调用同一个 Get，没有改协议、画面渲染或 UI。

## 回归入口

```powershell
go test ./internal/remote -run '^TestDesktopGetDeniedPreservesOwnerSession$' -count=1
go test ./internal/api -run '^TestDatabaseConnectionProbe' -count=1
go test ./internal/web ./internal/database ./internal/credentials ./internal/backupcenter

# 终端 1：仅本地开发 fixture
cd frontend
node node_modules/vite/bin/vite.js --host 127.0.0.1 --port 5179 --strictPort

# 终端 2：仓库根目录，测试强制 loopback，使用 Edge 和内存 HTTP fixture
node acceptance/browser/v11-credential-backup-reliability-local.mjs
```

浏览器测试挂载真实 DatabaseManagementPage 和 SiteBackupDialog，并在 HTTP 边界模拟失败。覆盖：错误密码、正确密码、保存 503 不重试创建、成员凭据、新凭据、测试中切换主机、策略更新失败、策略更新成功及新建策略。不会连接生产服务器或操作真实数据库。

`frontend/test-fixtures/reliability.html`/`.tsx` 只用于 Vite 开发验收，不是生产构建入口，没有改动 App 路由、导航或布局。

## 验证记录

### 已真实执行

- 修复前，桌面回归测试失败：非归属查询后原用户得到 session unavailable；修复后 remote 包通过。
- 修复前，真实组件本地浏览器回归分别发现旧凭据变成错误密码、原备份策略消失；修复后 9 个 Edge 场景通过。
- 前端类型检查通过，55 个测试文件、173 项 Vitest 测试通过。
- api/database/remote/credentials/backupcenter/agenttunnel/agentsession/hostconnection 相关 Go 包测试通过；相关包 vet 通过。
- Vite 生产构建通过。两份 CSS 与修复前逐字节相同，SHA-256 分别为 `abafd60e239924211cebc5a09392e4514bb33eb2b03bcc9478862c10975ddaac` 和 `a0aca5acf61cd2999b8fdb7222a039ce71aab00f1411ee905d896d419f92ed0e`。
- 构建前后资源文件名集合均为 87 个且相同，只覆盖发生变化的文件，没有执行构建脚本中的递归删除。
- 版本控制内主模块的全量 Go 测试通过：`go test -p 2 ./acceptance/... ./cmd/... ./contracts/... ./deploy/... ./internal/... ./web/...`。这些目录覆盖主模块全部已跟踪 Go 源码。
- `scripts/v8-gates.ps1 -Gate fast` 通过：相关包测试、类型检查、173 项前端测试、契约一致性、V8-only、模块 AI 就绪、记忆/上下文/流式及 AI Ops 各项门禁、SQLite 运行时检查。
- 资源检查通过：缺失资源 0、未引用资源 0。
- Linux amd64/CGO=0 的 panel、agent、panelctl 交叉编译通过；这些是编译验证产物，不是已部署的生产发布包。
- 针对 desktop 与数据库 probe 的 `go test -race -p 2 ./internal/remote ./internal/api -run 'TestDesktop|TestDatabaseConnectionProbe' -count=1` 通过。

### 静态检查通过

- 原组件 JSX 和 className 保持原样；styles、Tailwind、布局和基础 UI 组件未修改。
- 新接口沿用 Gateway 的认证、限流、主机授权与审计路径；审计仅记录方法/路径，不记录测试密码。
- 契约生成同步前后端模型和版本信息，嵌入资源清单同步更新。首轮 web 测试发现旧资源清单不匹配，该问题纳入本次构建同步，未跳过断言。

### 环境与未执行边界

- 本次浏览器写入均发生在本地 HTTP fixture；没有覆盖生产凭据、删除生产策略、跨账号探测生产桌面会话或重启生产服务。
- 未创建生产测试账号、未更改生产角色/授权，未执行真实数据库 DDL、真实备份/恢复。
- 尚未发布到生产；源码/构建/测试通过不等于生产新版本验收通过。真实 Agent/SSH 数据库连接及生产故障注入需在协调发布后另行执行。
- 原始 `go test ./...` 会扫入已有未跟踪 `vm-data/tmp/20260927T025342Z` 中的历史下载程序，因多个 main 重复而失败。没有清理这些文件；改用上述覆盖已跟踪源码的六个根目录完成全量测试。
- 全量 `scripts/sensitive-scan.ps1` 未通过：将未修改的 `internal/probe/service.go` 中配置键 `settingToken = "globalping_token"` 误判为密钥字面量；已与 HEAD 原文件核对。这不是本次新增凭据，不为消除误报更改无关代码或放宽扫描规则。
- 未执行 `v8-gates -Gate full` 的整套发布流程，其 build:panel 含递归删除。依照用户的删除限制，采用独立目录构建、资源集合核对、仅覆盖变更文件及 manifestgen 的无删除方式完成构建验证。

推送目标沿用当前仓库的 `origin/feature/v1.1-development`；实际提交与远端同步结果以 Git 记录为准。没有切换、重置或强推分支，也没有提交原有未跟踪的二进制和历史临时目录。

## 生产验收补充：r140 暴露的策略 DTO 往返缺陷

2026-10-19 已将 `931f4dc` 发布为 `v1.1.0-931f4dc-r140`，服务切换约 2.2 秒，/health、/ready 返回成功，schema 保持 27，两份 CSS 与 r139 相同。发布前完成 PostgreSQL custom 格式备份并使用 pg_restore --list 确认可读取；旧版本及旧 current 链接保留，没有执行删除清理。

真实 Edge 验收已确认数据库正确密码先测试再保存、错误密码不写凭据且原凭据仍能查询；实际成员账号查询他人的桌面会话返回 404，原管理员查询同一会话仍返回 200。以上请求连接真实生产 API 和 Agent，不使用 HTTP fixture。

但网站备份弹窗更新返回 400，因此 r140 **不能作为第二项修复的验收完成版本**。原因是 `mapBackupSource` 出于保密目的隐藏 path、credentialId、includes、excludes；弹窗把列表 DTO 提交回 PATCH，后端按完整执行源校验时缺少 path。先前本地 fixture 提供了完整 source，未覆盖这个真实映射边界。

补充修复在后端更新入口读取并授权原策略；当请求是同一备份源的展示 DTO（未携带执行元数据）时，保留服务端已有路径、凭据引用和过滤规则。显式提交完整源的编辑仍按原流程校验，创建时间保留，不增加信息暴露，不更改前端样式。新增 `TestBackupPolicyRedactedListRoundTrip` 使用真实列表映射再 PATCH，修复前已实际复现 400；同时覆盖保存失败不改旧策略、源身份不匹配拒绝和显式完整源编辑。

后续版本需要重新发布并完成线上弹窗更新验收，才能报告三项全部完成。每次功能/缺陷完成标准统一为：修改与回归 → 更新文档并推送 → 备份和发布 → 生产实际验收通过 → 汇报；环境阻塞和未执行项目必须单列。
