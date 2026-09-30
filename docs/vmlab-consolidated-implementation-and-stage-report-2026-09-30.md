# Server Panel V1.1 虚拟机实验室：建设、功能实现与阶段汇总

日期：2026-09-30。工作区：`D:\1\qoder-v1.1-kickoff-20260915`。分支：`feature/v1.1-development`。

## 1. 当前结论

**虚拟机服务器核心链已取得隔离环境真实证据，但完整产品交付尚未完成。** 已通过的历史核心链包括官方镜像创建、可信 SSH、自动 Host 注册、文件操作、联网、监控、软件、关机开机与数据保留；Compose 也完成过产品生命周期。删除当时通过“首次关机超时失败 → 实际停机 → 产品对账回收”完成，不能表述为一次正常删除已经通过。

目前保留的新实例已通过页面创建并达到 SSH 就绪，继续用于模块联调。新实例上的网站内容链、ACL 和 Docker 软件安装已有真实结果；正式 guest broker 产品安装、数据库与备份恢复、应用、图形桌面、新删除等待流程及最终候选验收尚未完成。

本次汇总没有部署、更改实例或执行清理，仅核对 Git、源码、既有证据和运行环境。没有以 health/ready、代码数量、自动测试或完成百分比替代业务交付。

### 验证口径

- **真实执行通过**：产品操作并核对实际资源/持久状态，标明对应版本。
- **自动测试通过**：实际运行测试；模拟系统命令的故障测试不等同真实 systemd 安装。
- **静态检查/构建通过**：源码、类型、契约或构建检查，不等同可用。
- **未执行/未闭环**：仍需实测或实现，不预先降为低优先级。
- **外部失败**：有直接证据的上游错误，仍不能标为该业务链通过。

## 2. 版本与实际运行身份

| 对象 | 核实结果 | 说明 |
|---|---|---|
| 汇总前本地源码 HEAD | `b8a8a33cf6dc5448856823619ee7efb7d40d8089` | 本轮 fetch 后与远端开发分支一致 |
| lb01 隔离 Panel | `v1.1-vmlab-debug-r28` | 运行源码 `9b56f907bd0e833b732bf593e3e1b3940e6f99a8` |
| Panel 实际路径 | `/opt/server-panel/vmlab-debug-d952c0f6/r28-9b56f90-taskstage-route/server-panel` | systemd 有效 ExecStart 已核对 |
| Panel 服务 | `server-panel-vmlab-debug-d952c0f6-panel.service` | 本轮只读查询：active |
| Panel 二进制 SHA256 | `088f0b13716408e0eabcdf72ab368ef64712c3b02214f1b6aca6b29b3fc1eff5` | r28 部署记录，不是本轮重新读取二进制的结果 |
| 隔离 executor | r27，源码 `51ee63535887490067caef61b9459fd830f4de1a` | 后续 broker 修改未改变 executor 接口，继续复用 |
| executor SHA256 | `ed5e09c762596dc9b7e81b97f79eac78b7373f55f87f6ef444758f719c2cc6fa` | 既有构建与部署证据 |
| PostgreSQL | 隔离数据库 `server_panel_vmlab_debug_d952c0f6` | 当前 ready 报告 schema 23，不沿用早期 schema 18/19 |
| Agent 协议 | V8 | ready 协议检查 true |
| 最新本地构建 | `v1.1-vmlab-debug-r29`，源码 b8a8a33 | **未部署、不是最终发布候选** |

本轮于 2026-09-30 21:25（北京时间）读取 r28 `/ready`：status=ready，所有返回检查均为 true，包括数据库、schema、认证会话、契约、前端、Agent、监控、备份、AI/MCP 等。它们是运行前置检查，不能证明上述模块所有真实业务完成。

当前运行 V8 API contract：`53fbfc61f571175e88bc2b5889afb0cb9805053d6f45a765aad85579e8dc173f`。
当前运行前端 hash：`cdfc47d1ffdeeab3eca236c2287f7b0b12be5acd9047c17871eb0fa69ff18caf`。

r29 本地 Panel SHA256：`99282a12b8ec93e9d93073fa672dc91aded23c102de3c2db0ef67bb2782445bf`。
r29 本地 broker SHA256：`7cd175f0722329d6dd0569ccf2c525d1c5d8c952ffb63f678bd4143e08270bd5`。
r29 前端 hash：`6e74c48bc864895b1058e52a866477eafd3cca66d47870555c034a8c56d47d4c`。

### 实际测试入口

隔离 Panel 监听 lb01 的 `127.0.0.1:3300`，虚拟机页面路由为 `/app/vmlab`。浏览器脚本使用临时 SSH 隧道访问本地 `http://127.0.0.1:33001/app/vmlab`，脚本结束即关闭隧道。**这不是可长期直接访问的用户入口，不能把 `192.168.64.126:3300` 当作公开入口。** 最终候选的稳定使用入口仍需交付。

报告提交会形成文档新 HEAD；仅文档变化不会改变上述运行源码身份。当前工作树 r29 生成资源尚未提交，本次报告提交不会混入它们；`panel.exe`、`vm-data/` 与用户测试输出保留。

## 3. 已建设的架构

```mermaid
flowchart TD
  UI[React 虚拟机页面 / 创建表单 / 详情 / 控制台] --> VC[生成式 V8 Client]
  VC --> API[V8 Gateway / 鉴权 / 资源授权 / Handler]
  API --> S[VM Service / 生命周期编排 / 对账]
  S --> PG[PostgreSQL / 资源预留 / IP / 实例 / 操作记录]
  S --> TASK[持久 Task Center / 阶段 / 结果 / Audit]
  S --> EX[限定 Unix Socket / VM executor]
  EX --> LV[libvirt / KVM-QEMU / 管理 NAT]
  EX --> DATA[持久 VM_DATA_DIR / 基础镜像 / 独立磁盘 / seed]
  S --> SSH[可信 SSH 就绪检查 / 独立 Host Key]
  SSH --> HOST[正式 Host / 凭据 / 授权 / 工作台]
  HOST --> MOD[终端 / 文件 / 监控 / 软件 / 网站 / AI 等]
```

第一版使用现有 Panel、PostgreSQL、Task、Audit、凭据和 Host 工作台，不新增微服务集群或跨宿主调度。特权虚拟化操作由结构化 executor 接口执行，Panel 不整体改为 root；不接收用户原始 domain XML 或任意 shell 作为创建配置。

### 主要代码位置

| 层次 | 关键实现 |
|---|---|
| 页面 | `frontend/src/pages/vmlab-page.tsx` |
| 契约 | `contracts/vmlab.yaml`，生成式 Go/前端客户端 |
| 领域与编排 | `internal/vmlab/model.go`、`service.go`、`lifecycle.go`、`service_lifecycle.go`、`task_adapter.go` |
| 执行与虚拟化 | `internal/vmlab/executor_linux.go`、`libvirt_linux.go` |
| 初始化与身份 | `internal/vmlab/hostkey*`、`machine*`、`seed_iso*`、`guestreadiness*` |
| 镜像与数据目录 | `internal/vmlab/image_store*`、`layout*` |
| 数据库 | `internal/vmlab/repository*`、`internal/migration/postgres_schema.sql` |
| 删除等待 | `internal/vmlab/delete_shutdown*` |
| 网络前置部署 | `deploy/vm/configure-nat-forwarding.sh` |
| 软件 broker | `internal/software/broker_bundle*`、broker adapter、`internal/componentidentity/identity.go`、内嵌 installer/unit |
| 隔离联调 | `acceptance/browser/run-vmlab-debug.py` 与相关浏览器脚本 |

数据库实体包含 `vmlab_capacity`、`vmlab_images`、`vmlab_networks`、`vmlab_instances`、`vmlab_ip_leases`、`vmlab_disks`、`vmlab_operations`。实例、操作、IP 和预算有独立记录；不能仅根据进程启动写“就绪”。

## 4. 功能实现与真实完成度

| 功能 | 当前实现 | 验证与剩余缺口 |
|---|---|---|
| 官方镜像 | 固定官方 Ubuntu 24.04 Minimal amd64，qcow2，SHA256，NoCloud 模板；下载/缓存/校验/导入链 | 已验证缓存用于真实创建；下载取消、恢复等所有分支尚不能宣称均有本轮实测 |
| 多发行版 | 当前创建校验只接受已验证 Ubuntu 镜像 | Rocky/CentOS/openSUSE 等未交付 |
| 资源预算 | CPU/内存/磁盘预留、数据库事务、运行预检、承诺容量及操作记录 | 真实小规格创建通过；极限并发/重启故障完整实测未完成 |
| NAT/IP | 管理 NAT、网段冲突检查、受管 MAC/IP 与租约记录 | 旧实例联网通过；新实例软件源在修复转发后安装成功；严格新实例 HTTPS 状态断言仍待补 |
| 创建 | 名称、镜像、CPU、内存、系统盘、网络、凭据；长任务及阶段 | r19 与 r22 新创建、SSH ready、Host 注册真实通过 |
| 数据盘 | 结构化大小、ext4/xfs、挂载点校验，初始化逻辑 | 多盘分区/重启挂载持久化未取得完整真实证据 |
| Agent 自动安装 | 契约字段存在 | 后端明确拒绝 InstallAgent/AgentAutostart；尚未实现，不能因字段存在视为完成 |
| 桌面自动配置 | 契约字段存在 | 后端明确拒绝 Desktop；正式安装与网关未闭环 |
| 启停 | 正式 start/stop、实际状态读取、持久身份 | r19 关机再开机、SSH 与文件保留通过；当前新实例尚未重验 |
| 单独重启 | 当前契约没有独立 restart 路由 | stop→start 不等同产品“重启”动作已交付 |
| 可信 SSH | 每实例身份、cloud-init 保留 key、首次校验、seed 密钥处理 | 新建流程真实通过，r19 重启身份稳定；不关闭 Host Key 校验 |
| Host/工作台 | 稳定 UUID/hostId，Host 注册与授权，现有模块复用 | r22 正式 Host 创建通过；全部模块联动仍未闭环 |
| 文件 | 客户机主机级受控根，正式上传/下载/编辑 | r19 通过；r28 上传网站文件并读取真实内容通过；不暴露宿主 vm-data |
| 终端 | 产品 WebSSH 输入输出与连接 | r19/r28 相关操作有真实证据；全断线组合未重新覆盖 |
| 监控 | 客户机 CPU/内存/磁盘/网络/load | r19 实时采集通过；Prometheus 退化曾单独显示，不能称其历史查询全部通过 |
| 服务/进程/端口 | 现有工作台查询与支持操作 | r19 真实查询通过；所有写操作未逐项实测 |
| 软件 | 正式 Adapter、Task、inventory、健康核验 | Node.js 安装卸载 r19 通过；Nginx/acl/Docker 当前实例安装通过 |
| Docker/Compose | 受限 broker、结构化操作及归属限制 | 旧实例 Compose 生命周期通过；新正式 broker 产品安装尚待 r29 部署实测 |
| 网站 | 登录目录网站、作用域 ACL、事务式配置/回滚 | r28 页面配置、Files 上传、实际 HTTP 内容通过；启停删除全生命周期尚待补 |
| 数据库/备份 | 复用现有模块与任务/产物体系 | 当前 VM 独立库创建、数据库备份及恢复未完成；不能用文件备份替代 |
| 应用 | 现有应用能力及执行器条件 | 当前受限 broker 并不等于通用应用执行器；可丢弃应用生命周期未完成 |
| AI | 当前 Host/页面、流式反馈、取消/错误流程 | 当前上下文/普通流式已验证；当前 VM 的明确只读工具请求遇到上游 502，未通过 |
| 控制台 | 浏览器 xterm 串口 WebSocket | 旧实例 WS 打开有证据；不是图形 VNC/RDP 桌面 |
| 删除/保留磁盘 | `keep-disks` 与 `purge` 分开，任务、归属及核验 | 旧实例产品对账 purge 回收通过；正常一次删除改进仅测试通过，需新实例实测 |
| 普通用户 | 复用 Host 权限，页面创建当前存在管理员门槛 | 普通用户完整创建授权流程未交付验证 |

唯一已核对的官方目录条目：
- 来源：`https://cloud-images.ubuntu.com/minimal/releases/noble/release-20260905/ubuntu-24.04-minimal-cloudimg-amd64.img`
- SHA256：`46b0dbaffa6950a7da5ff2dc5ed34c46084610b3b6d1fae8f1ec2d7e953984a3`
- 最小系统盘：4 GiB；本轮实例：1 vCPU、1 GiB 内存、4 GiB 系统盘。
这是代码固定目录与既有缓存校验证据，不是本次重新联网确认“上游最新版本”。

## 5. 用户工作流与状态语义

### 创建

正常登录 → 虚拟机页面 → 选择已验证镜像和网络 → 配置资源与已有安全凭据 → 提交幂等创建请求 → 返回 taskId → 资源预检/预留 → 镜像准备 → 实例磁盘和 IP 分配 → libvirt 定义/启动 → cloud-init → 可信 SSH 检查 → 处理初始化 seed → 注册 Host 和授权 → 模块能力检查 → 就绪。

“进程运行”只能证明运行中；SSH 身份和连接失败时不得自动接受未知密钥或通过数据库改状态伪造 ready。离开页面不取消已接受持久任务。阶段来自正式 Task.stages，不是浏览器固定计时模拟。

### 使用与持久化

实例详情 → 关联 Host 工作台 → 所有模块使用同一 hostId → 产品终端/文件/软件操作 → 刷新与独立状态核对。关机仍保留配置预算与磁盘；再次启动必须保持预期 IP、SSH 身份和数据。面板重启后的完整实机恢复仍列为待验收。

### 删除

用户明确选择保留磁盘或彻底删除 → 同一个持久任务请求正常关机 → 实际查询停机 → 归属明确的定义/磁盘/IP/Host 等回收 → 验证 → 释放相应资源。

executor 原关机等待约 45 秒；修复后 Panel 在同一删除 Task 内有界追加等待最多两分钟，读取真实状态后继续，不重复发送关机、不默认强制断电、不无限等待。未知状态或超时仍保留资源并报真实失败。历史失败任务不改成成功。此改进尚待正常一次删除真实验证。

## 6. 实际验收记录

### 历史 r19 核心链：已通过部分，按版本复用

旧实例 `8f648cdd-d047-5901-a73f-def4669c0470` 已删除，不再重建旧 pin：

1. 新建官方 Minimal 实例、可信 SSH、自动 Host 注册。
2. 产品终端输入输出，文件上传/编辑/下载。
3. 客户机默认路由、DNS、HTTPS 官方源访问及 apt 更新。
4. 真实监控，以及服务/进程/端口查询。
5. Node.js 正式安装、健康检查、卸载。
6. 关机再启动，SSH 指纹及文件内容一致。
7. Compose 软件安装，inventory 与 `docker compose version` 均为 `2.40.3+ds1-0ubuntu1~24.04.1`。
8. 产品 Compose 校验/pull/up/状态/logs/stop/down，Task 与 Audit 一致；logs 首次 429 后有界退避成功。
9. 首次删除 Task `d8b4757f-661d-5828-a8fe-154f59eacf45` 真实失败；停机后产品 reconcile 完成回收。独立检查定义、实例目录、有效 IP/磁盘记录、活动 Host 和预留为无/零；保留共享镜像及管理网络。

旧 VM 的受限 broker 当时通过授权安装，**不能作为后来正式 Software broker 安装入口已验证的证据**。

### 当前保留实例：r22 创建，r28 联调

- 名称：`delivery-20260930`。
- 实例：`e4f16a34-a42f-5af5-a758-32a3629e7b6f`。
- Host：`host-vm-e4f16a34-a42f-5af5-a758-32a3629e7b6f`。
- IPv4：`10.254.77.100`；管理网 `10.254.77.0/24`。
- 创建 Task：`825cb5fa-d441-5f69-a499-77a4ab13ece7`，达到 success 与 SSH-verified ready。
- Nginx 重试 Task `5112d285-8e7d-4602-91fe-1b6ad08fa923` 安装成功，inventory 刷新一致。
- ACL Task `3ddc7104-13d8-472d-8b4b-a4fe7d38c34e` 成功。
- Docker 软件 Task `62820633-9f28-4f5a-b0c9-d45861fecc54` 成功，inventory 一致；这不代替 daemon/broker 写能力实测。
- r28 网站使用 `/home/ubuntu/www/vm-delivery`、隔离端口 43127。产品页面更新配置，Files 上传 index，客户机 HTTP 返回精确内容 `VM delivery website real content 20260930`。
- 在客户机通过 Files 上传测试程序并经产品 Terminal 执行，真实 Linux ACL mask 保留及配置/重载失败回滚用例通过。
- 实例继续保留；当前未执行新实例最终启停、完整应用/数据库/桌面和删除，不能标全链通过。

### AI 实际结果

r28 当前 Host/页面上下文与即时用户回显通过，已测反馈 67–77 ms；普通回答没有 Unicode 替换字符，但未出现工具事件，因此不计为 MCP 读取通过。

明确 CPU 工具请求两次都在工具执行前遇到上游 HTTP 502：

| 请求编号 | context_ready | 上游错误事件 | 结论 |
|---|---:|---:|---|
| `8956004a-2113-49d9-a8de-57f06d45de8b` | 1080 ms | 4431 ms | 问题保留、结束等待；无工具成功 |
| `3fa98ca2-69c4-4f0d-a771-99f21304bb50` | 1120 ms | 6844 ms | 同上 |

这些是阶段时间，不是成功回答 TTFB/总耗时。没有用 capability probe 代替聊天首字，也没有额外重复 Provider 请求获取诊断。另观察到 `memory_degraded`，其根因尚未调查，应与外部 502 分开。

## 7. 主要根因与已落实修复

| 问题 | 已证实根因 | 处理 | 当前验证层级 |
|---|---|---|---|
| 首次 SSH 身份冲突 | cloud-init 重新生成注入的 host key，seed 生命周期与身份预期矛盾 | 每 VM 独立 key；禁止 cloud-init 重生成；连接核验后封存/替换 seed 秘密 | 新建和历史重启真实通过 |
| 删除误早失败 | RPC 停机期限短于客户机真实停机过程 | 同一 Task 有界持续读取停机，不重复副作用 | 回归测试通过，正常一次删除待实测 |
| Host 删除后 Task 历史 403 | 历史读取仍依赖已移除 Host | 管理员可读持久 Task/log；cancel/retry 仍检查实时授权 | r21 浏览器 admin 200、member 拒绝 |
| 创建进度只显示泛化运行 | 实际 stages 未进入 V8TaskResult | 同步契约、客户端、VM 阶段 UI | 自动检查通过；不是伪造进度 |
| AI 设置跳转/表单消失 | 全局路由被 Host 上下文改写；section parser 未去 query | 保留全局入口，解析前去 query/fragment | r24 普通登录产品配置通过 |
| AI 中文乱码 | 流过滤器按 byte 截断 UTF-8 | rune 边界缓存与 ASCII 标记处理 | 测试及 r28 普通回答通过 |
| 客户机软件源超时 | 宿主 ip_forward=0，NAT 规则虽在但不能转发 | root-owned 部署前置配置只启 IPv4 转发；executor 只读拒绝缺前置 | Linux 拒绝测试及真实软件重试通过 |
| Website 403 | home750 阻断 Nginx worker；目录不符合实际 Files 登录权限 | 登录目录 www；限定 worker traverse ACL，保留 mask/已有 ACL | r28 内容链真实通过 |
| Website 配置部分成功报失败 | 可预测备份路径及 root-owned staging 无法安全清理 | mktemp、显式清理、config-test/reload 失败恢复 | Linux 实际回归与网站操作通过 |
| Docker 权限被误当停机/Host 越权 | socket stderr/exit 丢失，客户端泛化处理 host 403 | 区分 daemon 与 socket 权限，保留 Host 上下文 | 历史浏览器与自动回归通过 |
| Compose 软件包名不匹配 | Ubuntu catalog 使用 compose-v2 | Adapter 按实际包处理安装/卸载及 inventory | r19 正式安装/版本通过 |
| broker 仅验收手装 | 没有正式产品安装入口与持久失败恢复 | b8 增加 Software 入口、同版本二进制、固定 installer、恢复快照和真实健康核验 | 代码/自动 Linux 测试通过；产品安装未执行 |

这些是功能正确性与使用流程问题，不能全部称为外部环境阻塞。

## 8. 最新 broker 建设与边界

正式 `panel-docker-broker` 软件入口已写入代码，复用确认、依赖 Docker、Task、Audit 与 inventory。当前适配 Direct SSH、Linux amd64，禁止 root SSH/Agent 任意 fallback。读取同 Release 的固定二进制，验证 root-owned 不可写路径、唯一 SHA256SUMS、ELF ABI、源码 commit 与 V8 协议身份。

通过受认证 SFTP 私有暂存、固定内嵌安装器和 systemd unit，安装/修复/升级/卸载使用锁及持久恢复快照。promotion、启动、卸载或权限撤销失败时恢复此前受管状态；无法确认 service 停止时保留恢复材料，不删除不确定资源。取消关闭专属传输连接，错误不吞掉。

Task success 必须来自新读取的受认证 broker status：请求 handled/success 且 daemon running。安装目录存在或进程启动不等于成功；inventory 能显示已安装但不可用。

**现有 broker 仍是受限操作配置，不能宣称通用 Docker/Compose/应用能力已完成。** 它限制批准镜像、资源、Panel 标签与指定 acceptance 项目，禁止任意命令、宿主挂载、privileged、devices 等；需要进一步把正常用户项目流程在约束下正式支持。主 Agent 没有改为 root，也没有直接加入 docker 组。

Spec/Standards 静态复审未发现该修复剩余阻断项，但不是 Maxwell 全量审查或真实产品安装证明。本轮未运行 Maxwell，不伪造插件结论。

## 9. 数据目录、预算与空间

持久数据目录：`/var/lib/server-panel/vm-lab-debug-d952c0f6/vm-data`。包含镜像、下载、实例独立 disks/seed、备份和 tmp；不放入替换 Release，构建产物与 Git 不提交镜像或磁盘。

客户机 Files 的正式受控目录以登录账户为边界，不使用宿主 vm-data 或验收 /tmp 目录作为产品默认根。共享基础镜像与实例磁盘分离；保留磁盘与 purge 语义不同，不能从磁盘稀疏实际占用推出无限承诺容量。

此前预算观测：宿主 4 CPU、预留 2 CPU；内存总量 3,953,971,200 bytes、预留 1,976,985,600 bytes。现有测试选择 1 GiB VM，而非降低预留硬塞 2 GiB。此数据是此前观测，当前桌面额外需求尚未测量，不能提前定为确定容量阻塞。

本轮只读磁盘核对：VM_DATA_DIR 位于 `/dev/mapper/centos-root`，挂载 `/`，总 18,238,930,944 bytes、已用 13,312,987,136、可用 **4,925,943,808 bytes（约 4.59 GiB）**、使用率 73%。文件系统可用量不是 VM 最终可分配预算，仍须扣除安全余量、已有承诺及临时峰值。

### 已授权清理的准确记录

先核对有效 service/process/maps/open files、真实路径、符号链接及挂载边界，再清理明确未引用产物：
- `/opt/server-panel/vmlab-debug-d952c0f6` 下 r6/r7/r8/r9/r10/r11/r14/r15/r17/r18/r20 对应旧调试目录。
- 精确旧上传文件 `/tmp/server-panel-vmlab-debug-r17`、`/tmp/server-panel`、`/tmp/vmlab-debug-d952c0f6-r15.tar.gz`、`/tmp/server-panel-panel-admin-r16`。

当时可用空间由 5,466,255,360 增至 6,533,095,424 bytes，回收 1,066,840,064 bytes（约 0.994 GiB）。之后新实例/调试组件继续消耗空间，所以不能把清理后 6.53 GB 当作当前余量。当前/回滚组件、executor、管理工具、基础镜像、数据库与业务资源未在该清理中删除。本次报告没有继续删除文件。

## 10. 测试、门禁与证据限制

已实际执行并记录的检查：
- 受影响 Go VM/Software/API/operations/AI/dockerbroker 等 targeted tests，以及对应 vet。
- r21 功能组 Integration：相关 Go 包、前端 typecheck、30 文件/96 测试；这些不是 b8 最终 Full Gate。
- 契约、客户端一致性检查；Task stages 已同步。
- r29 前端 typecheck、生产构建、build:panel、Manifest/资源引用检查通过。
- Linux executor NAT 前置拒绝测试在 lb01 真实执行。
- Linux ACL 与 Website 回滚测试在客户机经产品传输/终端执行。
- b8 Linux broker 安装器故障测试约 17.27 秒：binary/unit/env promotion、restart、SIGKILL、rollback stop/copy/member、disabled/inactive、撤销组失败与重试；路径、checksum、ABI、身份及假健康检查也通过。
- helper 语法及 git diff --check。

安装器故障测试执行真实脚本，但使用隔离目录与替代账户/service 命令，**不是在当前 VM 正式安装 systemd broker 的业务验收**。Linux-only broker 在 Windows 直接 go test 不适用，已改用 Linux 构建/测试，不算全平台 Full 通过。

当前没有对 b8/r29 完成最终 Full Release Gate、不可变发布包、最终候选部署与核心重验。旧 Full Gate 仅覆盖当时源码；不能移植为当前版本最终证据。

主要证据源：
- `docs/updates/2026-09-28-v1.1-vmlab-compose-and-space.md`：r19/r21/r22/r28 及 broker 检查点。
- `docs/vmlab-progress-and-construction-report-2026-09-27.md`：历史失败及暂停状态，已被后来真实核心结果部分取代。
- `docs/v1.1-product-requirement-gap-matrix-2026-09-24.md`：全产品原始差距；不是当前每模块真实通过证明。
- 当前源码、Git、前端 manifest 及本次只读 ready/service/磁盘核对。

## 11. 当前阶段与剩余工作

当前阶段是：**核心流程已有隔离实测，正在收敛正式权限安装入口和模块联动，尚未进入最终候选发布完成状态。**

按依赖继续：
1. 将同源 r29 Panel/broker 增量部署到隔离环境，核对版本、契约、前端和健康；保留 r28 回滚。此步未执行。
2. 同一保留实例经 Software 产品入口安装/修复/卸载 broker，验证授权写能力、daemon 故障、Task 和 Audit；补正常项目能力边界。
3. 补独立数据库与账号准备的正式入口、数据库备份/恢复与真实 hash/数据核验；完成隔离应用、网站完整生命周期。
4. 完成当前 VM AI 真实工具查询，区分上游 502 与 optional memory 退化，不重复执行写副作用。
5. 明确桌面安装与网关主机配置、短期授权/凭据隔离、真实画面输入重连；测量资源后判断是否需要资源追加。
6. 当前实例产品启停/身份/数据核对，验证正常一次删除等待继续及定义、磁盘、Host、IP、预算回收；历史失败仍保留。
7. 收敛 Agent 自动安装、独立重启、普通用户创建、多发行版等明确尚未满足需求，不能悄悄移除范围。
8. 功能稳定后从已提交源码执行必要完整门禁、构建不可变候选、授权非生产部署、最终核心页面验收并提供稳定入口。

目前不能准确宣称 P0/P1 均为零：正常删除和正式特权安装仍有实测缺口；数据库/应用/桌面存在功能与证据缺口；上游工具请求失败需继续分层处理。上述状态既不是“完全没做出来”，也不是“已整体交付”。

## 12. 本次汇总交付

本报告集中记录实现、用户流程、代码检查点、真实版本、历史复用范围、已修复根因、未闭环功能及空间变化。报告提交仅包含该文档，保留未提交 r29 生成资源和无关用户文件；不合并 main、不创建 tag、不连接或修改生产。

**最终判定：VM 核心服务器能力部分已真实可用；完整虚拟机实验室产品仍未交付完成。** 本次报告不作新的业务 PASS、不替代后续连续实施。
