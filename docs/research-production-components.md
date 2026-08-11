# 生产管理面板组件选型研究（2026-08-11）

本笔记只记录可追溯到项目官方文档、官方仓库或官方许可证文件的一手资料。目标是为 3.0 的远程连接、监控和 Kubernetes 单机安装能力提供选型边界；不包含业务代码改动，也不把任何组件直接视为“安装后即满足生产要求”。

## 结论摘要

| 场景 | 推荐组件组合 | 采用方式 | 不建议的做法 |
| --- | --- | --- | --- |
| Linux WebShell | 现有 `@xterm/xterm` + 服务端受限 PTY/SSH 网关；可选 `ttyd` sidecar | 面板负责管理员认证、目标主机授权和会话审计，终端只负责渲染 | 直接把 ttyd 以 root 和公网监听暴露 |
| Windows/VM 图形远程桌面 | Apache Guacamole + `guacd`，RDP 优先，VNC/noVNC 作为兼容通道 | 以受控代理方式接入，连接配置通过短时令牌传递 | 将 RDP 密码写入前端、把 VNC 作为高画质 RDP 的等价替代 |
| Linux/Windows 主机监控 | Prometheus + `node_exporter` + `windows_exporter` | exporter 仅绑定管理网/隧道地址，TLS/认证由 exporter 或反向代理提供 | 将 `/metrics` 暴露给公网，依赖 SSH 每秒轮询 |
| 单机 Kubernetes | 首选 K3s single-server；需要上游一致性或后续 HA 时选 kubeadm | 版本固定、校验和验证、安装后执行健康检查 | 把 minikube 当成生产集群，或无版本约束地执行 `curl | sh` |

## 1. 浏览器 WebShell 与终端连接器

### xterm.js（当前前端基线）

- 官方定位是浏览器终端渲染组件，不是 shell，也不是 SSH 客户端；官方示例要求把它连接到 PTY/SSH 等后端。项目核心为 MIT 许可证，提供 CJK、IME、主题、可访问性以及可选 WebGL 渲染器。
- 官方只承诺最新 Chrome、Edge、Firefox、Safari 等现代 evergreen 浏览器；不应把旧版 IE/旧 Chromium 作为 3.0 的支持基线。
- 官方下载文档明确建议使用 npm 或官方 tagged release，任意 Git commit 不视为生产就绪版本。
- 对本项目的建议：继续使用已经本地托管的 `@xterm/xterm`，把增强点放在 PTY 生命周期、SSH host-key 校验、断线重连、背压和审计，而不是替换成熟渲染层。
- 主要安全边界：xterm.js 本身不会限制命令、文件或权限；所有权限必须由后端 SSH/PTY 会话和面板授权层实现。WebSocket 必须校验 Origin、会话令牌和目标主机绑定，不能仅依赖浏览器 UI 隐藏按钮。

官方资料：

- [xterm.js 官方仓库与 MIT 许可证](https://github.com/xtermjs/xterm.js/)
- [xterm.js 官方 API 文档](https://xtermjs.org/docs/)
- [官方生产下载说明](https://xtermjs.org/docs/guides/download/)

### ttyd（可选高性能 sidecar）

- ttyd 是基于 libuv 和 WebGL2 的独立 Web 终端服务，官方列出 CJK/IME、ZMODEM/trzsz、Sixel、SSL、基础认证、Origin 检查、最大客户端数和跨平台支持；许可证为 MIT。
- 它更适合作为单台受控主机的终端 sidecar，而不是面板内的连接协议。部署成本低（静态二进制或系统包），但需要额外进程、端口、反向代理和生命周期管理。
- `-u/-g` 可降权运行，`-O` 可限制跨 Origin，`-c` 可启用基础认证；`-W` 默认关闭写入权限时可作为只读观察。生产集成仍需由面板签发短时会话并在代理层校验，不要把固定密码或 root shell 直接嵌入页面。
- 适配建议：如果现有 PTY/SSH 网关已经稳定，优先保持统一审计链；只有在需要 Sixel/ZMODEM 或极高终端吞吐时，才以隔离 sidecar 方式接入 ttyd。

官方资料：

- [ttyd 官方仓库、参数、浏览器支持和 MIT 许可证](https://github.com/tsl0922/ttyd)

## 2. Windows 在线远程桌面与虚拟机连接

### Apache Guacamole（首选）

- Apache Guacamole 是无客户端 HTML5 远程桌面网关，官方支持 RDP、VNC 和 SSH；用户只需要现代浏览器，不需要安装插件。项目采用 Apache License 2.0。
- 架构由浏览器端 Guacamole client、Web 应用和 `guacd` 代理组成。`guacd` 负责加载协议插件并连接远端桌面，Web 应用只处理 Guacamole 协议；这使面板能够统一承载 Linux SSH 和 Windows RDP。
- 官方手册提供 TOTP、OIDC、SAML、LDAP、RADIUS、连接限制、会话录制、Vault、SSL 终止以及签名加密 JSON 外部认证等扩展。适合把本项目已有的管理员登录和主机列表映射为短时、最小权限连接授权。
- 部署成本高于直接 xterm：至少要维护 Guacamole Web 应用、`guacd` 和配置/数据库（选择认证扩展时）。建议独立容器或 systemd 服务隔离，并只允许面板后端访问 `guacd`。
- 高画质与流畅性边界：最终画面受 RDP 编码、网络 RTT、浏览器 Canvas/WebGL 和目标 VM 性能影响；“高画质”不能只靠前端 CSS 保证。应在连接配置中显式限制剪贴板、磁盘映射、打印、音频和文件传输，并记录会话开始/结束/目标主机。
- 安全限制：连接凭据不能写入前端或 URL；使用 Guacamole 的 token/外部认证时应设置过期时间、绑定管理员和主机，HTTPS/WSS 全链路保护，`guacd` 不对公网监听。

官方资料：

- [Apache Guacamole 官方主页、协议和 Apache 2.0 许可证](https://guacamole.apache.org/)
- [官方架构说明（client、Web 应用、guacd）](https://guacamole.apache.org/doc/gug/guacamole-architecture.html)
- [官方配置手册](https://guacamole.apache.org/doc/gug/configuring-guacamole.html)
- [官方 TOTP 多因素认证](https://guacamole.apache.org/doc/gug/totp-auth.html)
- [官方签名加密 JSON 外部认证](https://guacamole.apache.org/doc/gug/json-auth.html)

### noVNC（兼容通道，不替代 RDP）

- noVNC 是 HTML5 VNC 客户端/库，主要许可证为 MPL 2.0；官方声明支持现代桌面和移动浏览器，并列出 Chrome/Firefox/Edge 89、Safari 15 等最低已知版本。
- 它支持缩放、剪贴板、触控、多个 VNC 编码，但服务器必须支持 WebSocket，或额外部署 websockify；它不直接实现 Windows RDP。
- 适用场景是 QEMU/LibVNCServer/VNC 已经存在的虚拟机控制台；如果目标是 Windows RDP，应优先 Guacamole 的 RDP 通道，避免为 VNC 额外安装服务并牺牲 NLA/远程桌面能力。

官方资料：

- [noVNC 官方仓库、浏览器要求、功能与 MPL 2.0 说明](https://github.com/novnc/noVNC)
- [noVNC 官方嵌入说明](https://github.com/novnc/noVNC/blob/master/docs/EMBEDDING.md)

## 3. 可控监控采集栈

### Prometheus + node_exporter/windows_exporter（生产默认推荐）

- Prometheus 本身是 Apache License 2.0 的监控和时序数据库；官方 node_exporter 指南说明它以单个静态二进制暴露硬件与内核指标，Prometheus 通过 `/metrics` 抓取，常用抓取周期示例为 15 秒。
- Linux 使用 `node_exporter`；Prometheus 官方明确指向 `windows_exporter` 作为 Windows 对等采集器。windows_exporter 官方支持 CPU、内存、磁盘、网络、服务、IIS、Hyper-V、RDS 等 collector，MIT 许可证，并支持 `--web.config.file` 配置 TLS 和认证。
- 部署代价可控：每台主机一个 exporter，中心面板/Prometheus 负责抓取、降采样和图表；不需要每次监控刷新都建立 SSH。静态二进制适合面板软件页的一键安装，但必须按 OS/架构选择并校验 SHA256/签名。
- 安全边界：exporter 默认是 HTTP 指标端点；应绑定管理网地址或 SSH/VPN 隧道，或启用官方 web config 的 TLS/认证，再由 Prometheus 抓取。公网不得开放 9100/9182；禁用不需要的高权限 collector，限制防火墙来源和反向代理路径。
- 数据模型建议：面板只展示 PromQL 聚合后的四个核心序列（CPU、内存、磁盘、网络），把完整指标和长期保留交给 Prometheus/兼容 TSDB；WebSocket 只推送增量，避免每个浏览器轮询 SSH。

官方资料：

- [Prometheus 官方 node_exporter 指南](https://prometheus.io/docs/guides/node-exporter/)
- [node_exporter 官方仓库与 TLS web config](https://github.com/prometheus/node_exporter)
- [node_exporter Apache 2.0 许可证](https://github.com/prometheus/node_exporter/blob/master/LICENSE)
- [windows_exporter 官方仓库、collector、TLS/认证和 MIT 许可证](https://github.com/prometheus-community/windows_exporter)
- [Prometheus 官方仓库与 Apache 2.0 许可证](https://github.com/prometheus/prometheus)

### Netdata Agent（低延迟可选）

- Netdata Agent 为 GPLv3+，官方强调 per-second 采集和本地保留原始数据，适合需要秒级单机体验的场景；Agent 可独立运行，也可连接 Netdata Cloud。
- 官方安全设计说明：本地 dashboard 通常未认证，依赖 LAN 隔离/防火墙；可配置 TLS、ACL、Bearer token 或认证代理。默认还会发送匿名统计信息，生产/合规环境需要显式评估并关闭或按组织策略处理。
- 代价与限制：每台主机运行完整 Agent，指标量和资源开销大于 node_exporter；GPLv3+ 对将 Agent 集成进闭源分发产品的合规要求更高。若面板保持 MIT/Apache 友好分发，建议将 Netdata 作为可选外部 agent，而非静态内嵌库。

官方资料：

- [Netdata 官方 Agent 安全与隐私设计](https://learn.netdata.cloud/docs/security-and-privacy-design/netdata-agent)
- [Netdata 官方单 Agent 部署](https://learn.netdata.cloud/docs/netdata-agent/)
- [Netdata Agent GPLv3+ 和数据主权说明](https://www.netdata.cloud/about/)

### Telegraf（多协议采集可选）

- Telegraf 是插件驱动的 agent，官方插件目录覆盖 Linux、Windows、数据库、消息队列、HTTP、Prometheus、Proxmox 等大量输入/输出；适合主机指标之外的业务组件采集。
- 配置和部署复杂度高于 node_exporter，插件选择不当会产生高基数和额外凭据；官方文档对某些插件标注弃用、许可证要求、外部命令和权限依赖。若采用，应只开放明确白名单插件、固定 interval、过滤 tags，并把密钥放 secret store。
- 3.0 阶段可先提供 Prometheus exporter 套件；Telegraf 作为高级“组件监控”选项，避免默认给每台主机装一套大而全的 agent。

官方资料：

- [Telegraf 官方插件目录（Linux/Windows/数据库/Prometheus 等）](https://docs.influxdata.com/telegraf/v1/plugins/)
- [Telegraf 官方插件配置说明](https://docs.influxdata.com/telegraf/v1/configure_plugins/)
- [Telegraf 官方安装说明](https://docs.influxdata.com/telegraf/v1/install/)

## 4. Kubernetes 单机安装路径

### K3s single-server（面板默认推荐）

- K3s 官方 quick start 明确说明：单节点 server 安装就是包含 datastore、control-plane、kubelet 和 container runtime 的完整 Kubernetes 集群；安装脚本会注册 systemd/openrc 服务、自动重启并写入 kubeconfig。K3s 官方仓库为 Apache 2.0。
- 部署代价低：单个二进制/服务，适合面板执行单机安装和后续通过 `K3S_URL`/token 加入 agent。要把“最新版本/旧版本”落地为可靠功能，必须在软件目录中维护经验证的版本清单、架构映射、下载 URL、SHA256 和最低内核/发行版要求；不能无条件执行浮动 `latest`。
- 安全限制：安装 token 位于 `/var/lib/rancher/k3s/server/node-token`，属于集群根凭据，不能进入日志或前端；API 6443、kubeconfig、Ingress 和默认 ServiceLB 必须按网络边界处理。单节点没有控制面高可用，主机故障即集群不可用。

官方资料：

- [K3s 官方单节点 quick start](https://docs.k3s.io/quick-start)
- [K3s 官方架构（单节点 embedded SQLite 示例）](https://docs.k3s.io/architecture)
- [K3s 官方仓库与 Apache 2.0 许可证](https://github.com/k3s-io/k3s)

### kubeadm 单控制面（需要上游一致性时）

- Kubernetes 官方 kubeadm 文档把它定位为符合最佳实践、可通过 Conformance 测试并支持 bootstrap/升级的集群构建工具。单控制面流程需要 deb/rpm Linux、至少 2 GiB RAM、2 CPU、完整网络连接、容器运行时、kubelet/kubectl 和 CNI。
- kubeadm 默认不让工作负载调度到 control-plane；单机实验/小规模业务需要显式移除 `node-role.kubernetes.io/control-plane:NoSchedule` taint。生产上游兼容性更强，但组件多、安装时长和失败回滚成本明显高于 K3s。
- 版本管理必须遵循官方 version skew policy：kubeadm、control plane、kubelet、kubectl 不能随意混搭。面板应在预检阶段验证目标 Kubernetes 版本、kubeadm 仓库、运行时、内核模块、swap 和 CNI，而不是等 `kubeadm init` 失败后再提示。

官方资料：

- [Kubernetes 官方 kubeadm 建集群](https://kubernetes.io/docs/setup/production-environment/tools/kubeadm/create-cluster-kubeadm/)
- [kubeadm 官方安装说明](https://kubernetes.io/docs/setup/production-environment/tools/kubeadm/install-kubeadm/)
- [Kubernetes 官方版本偏差策略](https://kubernetes.io/releases/version-skew-policy/)

### minikube（仅开发/验收）

- minikube 官方定位是 local Kubernetes，目标是学习和开发；需要容器或虚拟机管理器，默认单节点。仓库为 Apache 2.0。
- 适合面板的“安装后 smoke test”或开发环境，不应作为生产安装按钮的默认实现。它依赖 Docker/VM 驱动和本机资源，网络、存储、负载均衡行为与长期运行的服务器集群不同。

官方资料：

- [minikube 官方仓库与定位](https://github.com/kubernetes/minikube)
- [minikube 官方 start 要求](https://minikube.sigs.k8s.io/docs/start/)

## 5. 对面板实现的安全与验收要求

1. 远程连接配置和凭据只在后端保存/解密；浏览器只拿短时、单主机、单协议 token。所有 WebSocket 校验 Origin、CSRF/会话、主机授权和空闲超时。
2. SSH 继续强制 host-key 指纹或受控 known_hosts；RDP 启用 NLA/TLS，关闭不必要的剪贴板、磁盘、打印和文件通道；`guacd`/ttyd/noVNC 只监听内网或 Unix socket。
3. 上传和软件包下载必须采用 allowlist、大小/类型限制、临时目录隔离、SHA256/签名校验和最终路径 realpath 边界检查；禁止把官网 URL 直接作为 shell 参数执行。
4. 监控 exporter 使用管理网络、防火墙和 TLS/认证，面板通过 PromQL/聚合 API 获取数据；未采样时 UI 必须展示“等待采样”，不能用 0 冒充健康。
5. 一键安装前记录发行版、版本、架构、包管理器、可写目录、CPU/RAM/磁盘和联网状态；安装后验证 systemd 服务、监听端口、版本命令、健康 API 和重复执行幂等性。失败必须保留日志并允许重试/回滚。
6. 所有“最新版本”和旧版本都要落在可审计的版本清单中，包含官方来源、发布日期、SHA256、兼容矩阵和生命周期；生产默认不使用不锁定的 `latest` 标签。

## 6. 分阶段落地建议

- **3.0.1**：保持当前 xterm.js，补齐 PTY/SSH 会话超时、Origin、背压、审计和上传安全测试；新增 exporter 安装契约（node_exporter/windows_exporter）和 Prometheus HTTP API 适配。
- **3.1**：以独立服务/容器接入 Guacamole，先完成 Windows RDP 只读/可控会话、短时 token、主机授权、断线恢复和会话审计；noVNC 仅作为现有 VNC/QEMU 控制台适配。
- **3.2**：增加 K3s 单节点版本矩阵、校验和、幂等安装和可用性验收；kubeadm 作为高级路径，必须复用同一预检和版本锁定模型。
- **后续**：Prometheus 长期存储、告警规则、RBAC/审批、SIEM、HA Kubernetes 和多主机批量编排应作为独立能力，不应在单机“一键安装”中隐式完成。
