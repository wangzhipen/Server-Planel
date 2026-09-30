# Server Panel V1.1 虚拟机实验室阶段工作与验收报告

- 日期：2026-09-27
- 状态：**阶段报告；真实验收未通过；按用户要求暂停**
- 工作区：D:\1\qoder-v1.1-kickoff-20260915
- 分支：feature/v1.1-development
- 本地 HEAD：48cccd34c93b07637e661ae8c94e93322f8738ee
- 远端状态：执行状态显示本地分支与 origin/feature/v1.1-development 同步；当前工作区有大量未提交变更，不能把 HEAD 当作这些改动的提交身份。
- 验收环境：非生产 LB01 192.168.64.126 的隔离调试实例。没有连接或修改生产服务器。

## 结论

虚拟机实验室已有一条从镜像、资源预留、libvirt、cloud-init、SSH readiness 到正式 Host 注册的实现链；本轮围绕首次启动后 SSH Host Key 不匹配及页面路由问题做了定位和局部修复，并运行了针对性前端与 Linux 测试。

但最重要的真实闭环仍未完成：修复后的代码尚未用于创建一台全新的虚拟机。旧验收实例由于数据库中固定的 SSH 主机公钥与客户机实际公钥不一致，在重新启动后仍无法通过 SSH readiness。该实例已通过产品删除/对账流程清除；libvirt domain 与该实例目录已确认不存在，资源承诺为零。DHCP 租约是否释放尚未验证。因此本轮不能判定 VM 创建、初始化、工作台联动、重启持久化或完整资源回收通过。

## 本轮实际工作

### 1. 检查和修复的代码

- 虚拟机 cloud-init 首次启动配置增加 ssh_deletekeys: false 和 ssh_genkeytypes: []，使 Panel 预先生成并注入的 SSH Host Key 不被 cloud-init 重生成。
- NoCloud 持久化 seed 保留启动所需身份，但不保留首次引导使用的临时凭据。
- 首次 SSH 验证后，将原引导介质替换为不含 bootstrap secret 的持久 seed；实现和测试覆盖 seed 更换，以及 eject 后接受由 libvirt 管理的 ISO。
- 修复前端全局主机上下文同步：首次加载 /app/vmlab 或 /app/remote-desktop 时，不再因为恢复已选主机而跳转到主机概览；改为保留全局路由并同步 hostId 查询参数。
- 增加前端路由回归测试。上述改动未提交，也未推送。

### 2. 调试环境与执行链

使用 LB01 上隔离的 Panel、PostgreSQL、executor、Unix Socket 和 VM 数据目录，没有替换正式运行版本：

- Panel 服务：server-panel-vmlab-debug-d952c0f6-panel.service
- 隔离数据库：server_panel_vmlab_debug_d952c0f6
- executor 服务：server-panel-vmlab-debug-d952c0f6-executor.service
- executor Socket：/run/server-panel-vmlab-debug-d952c0f6-executor-runtime/executor.sock
- VM 数据：/var/lib/server-panel/vm-lab-debug-d952c0f6/vm-data
- 本地验收用 SSH 隧道已关闭；隔离调试 Panel 和 executor 服务仍在运行。
- executor 候选二进制部署前后 SHA256 一致：4d741f54043c42509fe02faf2e4a748ddff2aaf5fb27202e910c995225616909。正式调试 Panel 二进制未替换；旧 executor 二进制保留。

虚拟机预期业务流程为：

1. 浏览官方镜像目录，下载或复用缓存镜像并校验来源、格式和摘要。
2. 预检 CPU、内存、磁盘预算和 NAT 网段；通过数据库事务预留容量及 IP，阻止并发超配/重复分配。
3. 由任务中心驱动镜像准备、差分盘与 NoCloud seed 准备。
4. 通过受限 Unix Socket 向 executor 发送结构化请求，由 libvirt 定义、启动和检查虚拟机；不把任意 shell 或原始 domain XML 暴露给 Web 服务。
5. cloud-init 初始化后进行真实 SSH/Agent readiness 验证；只有连接验证成功才注册/标记 Host 可用。
6. 将该 Host 交给现有工作台，终端、文件、监控、软件等按同一 hostId 操作。
7. 关机/启动后核实客户机身份及持久数据；删除时核对任务、Host、凭据、domain、磁盘、IP 和容量预留，对账后按删除选项清理。

本轮实际执行到旧实例的 stop、start、readiness 失败、delete 失败保护和 reconcile 清理；没有走通一台新实例的第 1 至 7 步完整闭环。

## 真实验收过程与结果

验收对象是此前创建的隔离实例：

- 实例 UUID：fa1a2145-bdf4-5e36-aa62-e246cfefdbab
- Host ID：host-vm-fa1a2145-bdf4-5e36-aa62-e246cfefdbab
- 实例名：vmlab-debug-sealfix-20260927
- 镜像：Ubuntu 24.04 Minimal 官方云镜像；页面记录来源 https://cloud-images.ubuntu.com/minimal/releases/noble/release-20260905/ubuntu-24.04-minimal-cloudimg-amd64.img
- 页面记录 SHA256：46b0dbaffa6950a7da5ff2dc5ed34c46084610b3b6d1fae8f1ec2d7e953984a3
- 初始规格：1 vCPU、1 GiB RAM、4 GiB 系统盘；地址 10.254.77.100

结果：

- 客户机网络/SSH 22 端口可达，但 SSH 身份校验失败。数据库保存的 Host Key 与当时客户机 Host Key 不同；记录的截断 fingerprint 分别为 656bb19516935d65 与 781cdfb538c33b54。
- 产品界面 stop 任务成功，页面刷新后状态为 stopped。
- 产品界面 start 执行两次均未通过 readiness，任务显示 “virtual machine is not ready because guest SSH verification failed”。实际状态保持为运行中但未验证，未被错误标记成就绪。
- 针对该旧实例执行新的 seed seal 后再次启动仍失败。旧实例已有的 SSH pin 与客户机实际密钥不一致，不能仅用修复 cloud-init 的代码追溯修复这个已创建实例；本轮没有绕过身份校验或直接篡改 pin。
- 产品删除首次因无法确认正常关闭而被拒绝，实例变为 orphaned，且明确保留磁盘/资源，未假报删除成功。
- 随后产品 reconcile 报告 “VM, Host record, and managed disks were purged”，实例及 Host 被标记删除，CPU、内存、磁盘承诺均为 0。
- 之后的只读实况检查确认该 UUID 对应 libvirt domain 不存在、实例数据目录不存在。
- DHCP 租约检查没有得到有效结果：此前查询使用了错误的 libvirt network 名称。按现有命名函数推算的网络名是 spvm-00e967256099，租约释放仍是**未验证**，不能计为通过。
- 没有创建修复后的新 VM，也没有在重启后验证文件/磁盘持久性。未实际操作该 Host 的终端、文件上传下载、监控、软件安装卸载、控制台或远程桌面。

## 测试和门禁

| 类别 | 结果 | 证据边界 |
|---|---|---|
| 前端 TypeScript | 已真实执行并通过 | npm run typecheck |
| 前端路由回归 | 已真实执行并通过 | npx vitest run src/stores/app-store.test.ts，3 tests |
| Linux VM 定向测试 | 已真实执行并通过 | 包含 Host key 初始化、SSH readiness 顺序、持久 seed、seed seal、libvirt-managed ISO 等定向测试 |
| Git whitespace 检查 | 已真实执行并通过 | git diff --check |
| 浏览器 | 已登录隔离 debug Panel 并执行部分真实操作 | stop、start 失败、删除保护/reconcile；不是全流程浏览器验收 |
| 完整新建 VM 浏览器闭环 | 未执行/未通过 | 修复后的 executor 尚未用于创建全新 VM |
| VM 重启后 SSH/数据保留 | 未执行 | 旧实例 SSH readiness 失败 |
| DHCP lease 释放 | 未验证 | 曾查询错误网络名，未再次查询 |
| Terminal/Files/Monitoring/Software 联调 | 未执行 | 没有可验证就绪的新 VM |
| Docker/Compose、控制台/远程桌面 | 未执行 | 不属于本轮已验证结果 |
| Go 全量 test/race/vet/build、完整 Contract/Manifest、Full Release Gate | 未执行 | 本轮为局部迭代；尚未形成最终候选 |
| 最终 Release 部署与回滚演练 | 未执行 | 正式调试 Panel 未替换；executor 有隔离调试部署 |
| commit/push | 未执行 | 有大量未提交变更，暂停前未整理或提交 |

## 当前问题与风险

1. **P1：首次 SSH 身份固定仍缺一台新实例的端到端证明。**代码和 targeted tests 修复了 cloud-init 重新生成 Host Key 的机制，但旧实例已有的 pin 冲突使启动仍失败。只有创建全新实例并通过真实 SSH readiness，才能验证修复闭环。
2. **P1：VM 生命周期尚未验收。**没有证明修复后的创建、初始化、Host 注册、工作台操作、重启持久化和成功删除回收连续可用。
3. **待核实：NAT/DHCP/IP 回收。**实例磁盘和 domain 清理已核实，DHCP lease 未核实。
4. **P1：部署身份不完整。**隔离 executor 有本地候选构建和 SHA256 证据，但尚未以最终提交/清洁候选包完成完整构建部署；前端路由修复尚未部署到该 debug Panel。
5. **P2：全局页面路由修复尚未经过修复后运行版本的真实浏览器复测。**source regression tests 通过；此前用浏览器预置 localStorage 才绕过旧版自动跳转。
6. **凭据处置风险：**隔离调试环境中创建了临时测试管理员。一次本地工具输出意外回显了该口令；口令未写入本报告、仓库、正式环境或代码。临时账号是否已撤销/轮换没有证据，本轮没有进行账号删除或密钥操作。
7. **工作区保护：**当前分支与远端同步，但工作区有多处既有和本轮未提交修改，范围不能仅凭当前状态区分；panel.exe 未跟踪文件仍保留。vm-data/ 和验收临时材料未做本地删除。没有 commit、push、main/tag 变更或生产操作。

## 暂停点与恢复顺序

用户要求暂停后，本轮停止继续验收。恢复时建议按以下顺序执行，避免把不同阶段混为一个 PASS：

1. 先检查隔离环境中临时管理员账号有效状态；必要时通过授权的管理流程轮换其凭据，不在日志/报告输出秘密。
2. 只读核对隔离环境正确 NAT network spvm-00e967256099 的 DHCP lease、资源计数、debug services 和当前提交/未提交差异。
3. 将针对性 Linux 测试通过的 executor 与未提交代码身份再次核对；重新构建时记录源码 diff 与二进制哈希。
4. 修复/验证前端路由改动后，再用真实浏览器从全新会话打开 /app/vmlab。
5. 用官方缓存镜像创建全新独立验收实例，验证创建任务、云初始化、SSH 身份、Host 注册与刷新；再操作终端、文件、监控、软件。
6. 验证关机/启动后 SSH 和上传文件保留，再通过产品删除并核对 domain、实例目录、磁盘、Host/凭据关联、IP/lease、Task/Audit 和资源预算。
7. 仅在代码、契约和资源实现稳定后执行最终必要门禁，生成与运行版本一致的候选并部署到非生产验收环境；不要把本报告中的局部结果升级为完整通过结论。

## 2026-09-28 后续真实闭环（以上述历史状态为准的更新）

下列结果来自暂停后继续执行的独立浏览器验收，覆盖了修复后的新实例。它们更新本文较早的“核心流程未完成”结论；不等同于 V1.1 全部产品模块或正式 Release 已验收。

- 在 lb01 隔离 VMLab 上通过产品页面创建 Ubuntu 24.04 Minimal 新实例 `core-lifecycle-20260927`（实例 `8f648cdd-d047-5901-a73f-def4669c0470`，Host `host-vm-8f648cdd-d047-5901-a73f-def4669c0470`，地址 `10.254.77.100`）。SSH 首次就绪、Host 自动关联、真实终端输入输出、上传/编辑/下载文件字节校验均已实测。
- 通过产品关机和开机任务重启客户机后，SSH Host Key fingerprint 保持 `SHA256:/hkcBr9MbsPw1no0x0+hEGhYrdLCqtESaJEQyNy8S1E`；Host/IP 关联未变，修改后的文件仍可从新建 Files WebSocket 下载并逐字节匹配。Monitoring 返回真实 CPU、Memory、Disk、Network、Load；Services、Processes、Ports 返回实际数据。
- 客户机默认路由、DNS、`archive.ubuntu.com` HTTPS（200）及官方 apt 索引更新通过。Node.js 通过 Software 页面安装、Task 与健康检查通过后卸载，工作台确认包已不存在。Compose V2 同样通过 Software 安装；产品 Compose 页面验证并执行受限验收项目 pull/up/inspect/logs/stop/down，刷新 Docker inventory 后验收容器不存在；所有对应 Tasks 为 success 且 Audit 持久化了操作。未触碰业务容器。
- 产品 serial console WebSocket 开启/关闭通过。未安装图形桌面；本轮没有对 VM 安装桌面，也没有 RDP/VNC 图形输入验收，因此远程桌面仍未验证。
- 产品页确认删除该实例及磁盘。首个删除 Task `d8b4757f-661d-5828-a8fe-154f59eacf45` 因期限内未确认关机如实失败并保留资源；随后客户机实际关机后，通过产品“核对”动作完成受控 reconcile。独立检查确认 libvirt domain、实例目录、静态 DHCP 映射、DHCP 租约、活动 Host、IP lease 行、磁盘行均不存在，CPU/内存/磁盘承诺均为 0；共享网络和基础镜像保留。数据库仅保留删除 tombstone 中的历史 IPv4 文本，不存在活动分配。
- 删除 Host 后，管理员 Tasks 页面曾因 Host 记录缺失无法读取历史 Task。后端现已允许仅管理员读取既有任务详情和日志；取消/重试仍校验当前 Host 授权。`go test ./internal/api`、`go vet ./internal/api` 和 `TestWorkflowTaskHistoryReadableByAdminAfterHostRemoval` 通过；r21 新登录浏览器验证任务详情显示原任务仍为 failed、日志接口返回 HTTP 200（该原任务没有持久化日志行），Audit 显示 reconcile success。普通用户访问已删除 Host 任务仍被 403 拒绝。
- 本次实际操作时 r19 为隔离 Panel（提交身份 `48cccd3-dirty-ssh-pool-reconnect-r19`）；在 Host 删除回归修复后当前隔离 Panel 为 r21，版本 `v1.1-48cccd3-debug-r18`（与前端 manifest 版本匹配），提交身份 `48cccd3-dirty-task-history-admin-r21`，Panel SHA-256 `f2e8d11135ed2b407d505a869a61c738b4d36eb74a6f04762e2c81ddb2e5a0a8`。schema 23，Contract hash `53fbfc61f571175e88bc2b5889afb0cb9805053d6f45a765aad85579e8dc173f`，frontend hash `e36fa519df184ca670b8bb2fdaab4782dc72c8b95c1368a249e196915fadaaa1`。r21 `/health`、`/ready` 均 HTTP 200，ready 检查全 true。r20 曾因临时后端版本号不匹配前端 manifest 而返回 not-ready；r21 已修正并作为当前运行版本。旧 r19 与 r20 文件未删除。

### 尚未完成或未验证

- 远程桌面真实画面、键鼠、重连：未验证，当前测试镜像无图形桌面。
- AI 对该新建 VM 的当前 Host 上下文、读取和受控写操作：本轮没有真实验收证据。
- 数据库/网站/应用/备份等模块在该 VM 上的创建、持久化、授权、审计和恢复：未验证；本轮没有把已有其他主机的验收迁移为 VM 证据。
- 完整全仓 FULL RELEASE GATE、清洁候选包和正式 release 部署：未执行。本次 r19/r21 是隔离调试 Panel，不是正式候选；Git 代码尚未提交/推送。
