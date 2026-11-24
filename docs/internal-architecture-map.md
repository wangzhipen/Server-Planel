# `internal/` 架构分层地图与 `compatdb` 收敛路线（2026-11-24）

当前 `internal/` 下共有 **146 个顶层包**，其中 **132 个非测试 Go 文件** 仍通过 `internal/postgres/compatdb.go` 执行含 SQLite `?` 占位符或兼容语法的 SQL。为避免一次性大规模移动包路径带来破坏性重构，本文固化领域分层边界与渐进收敛规则。

---

## 一、7 大领域分层归组

| 领域层 | 职责 | 现有包清单 |
| --- | --- | --- |
| **1. 核心底座与存储** | PG 连接池、迁移、配置、密钥、许可、时间与公共工具 | `postgres`, `migration`, `repository`, `settings`, `credentials`, `keyrotate`, `license`, `dbtime`, `objstore`, `retention`, `runtimecontract`, `runtimepath`, `shellquote`, `textmatch`, `htpasswd`, `componentidentity`, `feature` |
| **2. 认证、审计与合规** | 登录/MFA/Passkey、API Token、操作审计、取证封存、日志审计 | `auth`, `apitoken`, `audit`, `auditcase`, `auditexport`, `auditholds`, `auditreport`, `auditrules`, `auditseal`, `cmdledger`, `oplog`, `logaudit`, `logcenter`, `logcluster`, `logctx`, `logship`, `panellog`, `secnotice`, `security` |
| **3. 主机与 Agent 舰队** | 受管主机、Agent 隧道/会话、黑匣子、文件/终端/进程/存储 | `hosts`, `hostapps`, `hostcompare`, `hostconnection`, `hostexec`, `hostlimit`, `hostmeta`, `hostprofile`, `hostsoft`, `hoststorage`, `agent`, `agentclient`, `agentpeer`, `agentsession`, `agenttunnel`, `blackbox`, `inventory`, `fileaccess`, `fileops`, `directfile`, `terminal`, `termrec`, `rootterm`, `transfer`, `batchexec`, `relay`, `guac`, `rfbserver`, `desktopaccounts`, `desktopdirect` |
| **4. 运维、容灾与自动化** | 备份与演练、试用期回滚、告警与自愈、监控拨测、软件与网站 | `backup`, `backupcenter`, `panelbackup`, `recovery`, `restoredrill`, `deletion`, `trial`, `healthwatch`, `healthcheck`, `alerthub`, `alerts`, `notification`, `remedy`, `autopilot`, `duty`, `monitoring`, `probe`, `insight`, `database`, `dbpitr`, `dbreplica`, `redisadmin`, `operations`, `sitessl`, `dnsprovider`, `netguard`, `portmap`, `guard`, `software`, `softwarebroker`, `market`, `marketrun`, `appcenter`, `cronlog`, `deployment`, `gitdeploy`, `gitforge`, `runbook`, `taskcenter`, `plugin`, `sysmail`, `updates`, `panelhost`, `panelmigrate`, `panelrelease`, `paneltls`, `installer`, `changelog`, `changetrack`, `clientdiag`, `diagnostics`, `vmlab`, `vmlabdesktop` |
| **5. Kubernetes 与容器** | K8s 交付/治理/网络/安全、蓝图、Docker 编排 | `k8s`, `blueprint`, `docker`, `dockerbroker`, `dockerops`, `dockerstats` |
| **6. AI 与工作区** | AI 对话/编排、MCP、只读与变更工具、评测与提示词 | `ai`, `aiauto`, `aieval`, `aiops`, `aiprompts`, `aireadiness`, `aitools`, `mcp`, `mcpserver` |
| **7. 网关、契约与测试支撑** | Gin HTTP 网关、V8 契约、服务装配、冒烟与验收 | `web`, `api`, `server`, `service`, `dashboard`, `contract`, `contracts`, `docgen`, `acceptance`, `smoke`, `testfixture` |

### 分层依赖约束
- **领域包不得反向依赖 `internal/api` 或 `internal/web`**。
- **跨领域协作统一通过小接口注入**（如 `hosts.User`、`healthwatch.Spec`），避免直接耦合对方内部存储实现。
- 新增子能力优先作为现有领域包的子文件（例如 `internal/k8s/{rightsizing,availability,image_scan,netpol,portforward,promote}.go`、`internal/trial/hostguard.go`），不再随意新增顶层 `internal/<pkg>`。

---

## 二、`compatdb.go` 渐进下线计划

1. **实时观测**：通过 `postgres.CompatHealth()` 输出 `NativePassthrough / LegacyRewritten / NativeRatio / CacheHitRatio`，并在单测中使用 `postgres.IsNativePGSQL(query)` 校验已迁移仓储不再触发重写。
2. **迁移顺序（按调用频次由高到低）**：
   - 第一批（高频写/查）：`audit`, `monitoring`, `alerthub`, `taskcenter`, `hosts`
   - 第二批（核心业务）：`auth`, `backupcenter`, `k8s`, `ai`, `trial`
   - 第三批（低频管理）：其余低频配置与扩展表
3. **测试策略**：当前部分领域单测使用 `modernc.org/sqlite` 内存库；迁移某仓储为原生 `$1` PG SQL 时，同步将该仓储测试切换到 PG testcontainer / `pgx` 集成测试，确保回归零遗漏。
