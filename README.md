# 服务器管理面板

## 当前版本：3.0.8

V3.0.8 认证一致性、Host 隔离、Agent 会话和 AI 助手闭环说明见 [`docs/v3.0.8-auth-agent-ai-closure.md`](docs/v3.0.8-auth-agent-ai-closure.md)。

## V1.9 主机操作与系统服务中心

已保存并启用的主机可在“操作”页查看系统概览、服务、进程和端口；服务动作和进程终止均受 Host ID、参数白名单、关键目标保护、二次确认与审计记录约束。该页面不是通用远程命令入口，完整边界见 [V1.9 文档](docs/v1.9-host-operations.md)。

V1.4B alert rules and Webhook notification behavior is documented in [`docs/v1.4b-alerting.md`](docs/v1.4b-alerting.md).

V1.5 durable software deployment task behavior is documented in [`docs/v1.5-software-task-center.md`](docs/v1.5-software-task-center.md).

V1.6 durable file transfer behavior is documented in [`docs/v1.6-transfer-center.md`](docs/v1.6-transfer-center.md). V1.7 AI operations assistant behavior is documented in [`docs/v1.7-ai-operations-assistant.md`](docs/v1.7-ai-operations-assistant.md).

原生 HTML/CSS/JavaScript 单页服务器管理面板，后端使用 Express、ssh2、WebSocket 和 multer。当前版本为 `3.0.4`，统一使用语义化 SVG 图标与生产运维交互，并包含管理员专用 JWT 鉴权、Direct/Agent 主机接入、生产就绪检查、审计日志、限流、分片续传、受保护文件工作区、Linux/Windows 主机列表、多主机 WebShell、实时/历史监控、告警规则和 Linux 软件部署任务。

3.0 组件与生产能力审计见 [`docs/v3-production-audit.md`](docs/v3-production-audit.md)，3.0.1 增量和外部组件边界见 [`docs/v3.0.1-production-features.md`](docs/v3.0.1-production-features.md)，3.0.2 连接稳定性修复见 [`docs/v3.0.2-connection-stability.md`](docs/v3.0.2-connection-stability.md)，3.0.3 Agent、UI 与实机验收见 [`docs/v3.0.3-connectivity-ui.md`](docs/v3.0.3-connectivity-ui.md)，3.0.4 Agent 接入闭环和 AI Provider 修复见 [`docs/v3.0.4-agent-ai-fixes.md`](docs/v3.0.4-agent-ai-fixes.md)，V1.3 SQLite 配置持久化与升级说明见 [`docs/v1.3-sqlite-persistence.md`](docs/v1.3-sqlite-persistence.md)，V1.4 历史监控与资源分析见 [`docs/v1.4-monitoring-history.md`](docs/v1.4-monitoring-history.md)，生产部署与回滚步骤见 [`docs/production-deployment.md`](docs/production-deployment.md)。生产环境不会通过关闭 TLS 或 SSH 主机指纹校验来绕过检查；管理后台会直接展示阻塞项和建议项。

## 启动

## 自定义 AI 服务商

在设置页的“自定义服务商与模型”区域，填写服务商名称、HTTPS 接口地址、模型名称和图片能力，点击“添加服务商与模型”后，条目会自动汇总到服务商下拉、模型预设和 AI 浮窗模型选择器。每个已保存条目都可单独测试，并显示测试中、连接成功或连接失败状态。服务商元数据仅保存于浏览器本地；API Key 按服务商隔离并始终只保留在 sessionStorage，不会写入本地配置、服务端或代码仓库。

AI 代理只接受不含账号、查询参数或片段的 HTTPS 基础地址，默认拒绝解析到本机或私网的模型网关，以防止 SSRF。受管内网网关需由部署人员显式设置 `AI_ALLOWED_ENDPOINT_HOSTS`（逗号分隔白名单）或 `AI_ALLOW_PRIVATE_ENDPOINTS=true`；后者仅适用于受控网络。AI 对话接口额外限制为每 IP 每分钟 20 次、每面板用户同时最多 2 个流式请求，连接关闭时会自动释放并发名额。

自定义服务商表单已收纳到 AI 助手设置的服务商选择器中，通过“✚”展开；添加后自动选中并同步至浮窗模型选择器。系统为每个服务商独立记录接口、模型和深度思考偏好，切回任一内置服务商会恢复其上次保存的配置，API Key 仍按服务商仅保存在当前会话。

AI 浮窗的回复状态会区分首次模型连接、深度分析和正文生成。首次请求在模型响应成功后立即切换为“正在生成回复”，同一会话后续提问不会重复显示连接提示；工具栏会保持稳定尺寸，避免模型、图片、清空和发送控件换行。

```powershell
cd server
npm install
$env:PANEL_AUTH_USER='your-login-name'
$env:PANEL_AUTH_PASSWORD='use-a-strong-password'
$env:PANEL_JWT_SECRET='use-a-long-random-secret'
npm start
```

若前后端分离部署，请把前端 `CONFIG.apiBase` 对应的源加入 `CORS_ORIGIN`（逗号分隔）；服务端会同步将这些源加入 CSP `connect-src`。

浏览器访问 `http://localhost:3000`。服务器上传文件保存在面板项目根目录的 `uploads/`；SSH 连接测试只验证目标主机，不会把普通上传自动写入远程 SSH 主机。

远程部署时，SSH 密码加密依赖浏览器 Web Crypto API，必须通过 HTTPS 访问。生产环境应设置 `REQUIRE_TLS=true`，并配置 `TLS_KEY_PATH`、`TLS_CERT_PATH` 和 `HTTPS_PORT`；证书缺失时服务会拒绝启动。SSH 连接建议设置 `REQUIRE_SSH_HOST_KEY=true` 与 `SSH_HOST_KEY_FINGERPRINTS=host:port=SHA256:...`。

所有 `/api/*` 路由（`/api/health` 与登录接口除外）都需要登录 Token。Web Shell 使用一次性、60 秒有效的 WebSocket ticket，不会把 JWT 放入连接 URL。SSH 密码可用面板主密码经 Web Crypto AES-GCM 加密保存，主密码和解密密钥不会持久化。

登录后可在“设置”中修改面板登录密码。部署时设置 `PANEL_AUTH_FILE`（例如 `/etc/server-panel/auth.json`），新密码会以 scrypt 哈希形式保存在该文件，并优先于初始环境变量密码生效。

WebShell 支持多会话标签、连接状态提示、失败会话自动释放、指数退避重连，以及清屏、复制选中内容、手动重连和全屏操作。终端字号设置会即时应用到所有已打开会话，移动端工具栏会自动换行。

终端仅在 SSH 交互 Shell 已就绪后才显示“已连接”，避免刚建立连接时输入的命令丢失。

AI 助手可在“设置”中配置 OpenAI 兼容的 HTTPS 接口、模型名称和 API Key。API Key 仅保存在当前浏览器会话，后端只在请求期间代理调用，不写入配置、日志或数据库；悬浮对话窗会提供当前页面、连接、文件和终端会话的摘要，不会发送 SSH 密码、私钥、文件内容或审计详情。

AI 设置内置 DeepSeek、智谱 GLM、Kimi 与通义千问 Qwen 的官方兼容接口预设，也支持自定义兼容接口。视觉能力按模型而非服务商判断：`deepseek-v4-pro` 可上传 PNG/JPEG/WebP/GIF 图片（单张最多 3MB），`deepseek-v4-flash` 保持文本模式。图片只在本次模型请求中传递，不会保存到面板服务器；深度思考会启用更审慎的回答策略及对应兼容参数。

AI 工作台以流式方式显示模型输出，并提供深度思考状态标识。模型选择器会标记视觉模型，输入区会同步显示图片能力状态；首次请求采用轻量加载指示，后续对话不会重复显示连接提示。当前预设模型为 `deepseek-v4-pro`、`deepseek-v4-flash`、`glm-5`、`qwen3.6-plus` 与 `kimi-2.7`；模型名称仍可手动修改，以适配服务商控制台实际开通的版本。
设置页的“测试模型”会用当前表单中的接口、模型和会话密钥发送一条最小请求，不写入对话历史；失败信息会保留上游 HTTP 状态和可安全展示的响应摘要，便于定位第三方兼容平台的路径或模型配置问题。

AI 设置字段和对话操作沿用面板既有的语义图标体系，包含服务商、模型、接口、密钥、深度思考、图片、清空和发送状态。
对话输入区可直接切换当前服务商的可用模型，切换只保存服务商、接口、模型和思考偏好，API Key 仍只留在浏览器会话中。

流式代理同时兼容 SSE 与部分兼容平台返回的普通 JSON 响应；根域名接口在 `chat/completions` 返回 404、405 或返回网关 HTML 控制台时会自动尝试 `v1/chat/completions`，便于接入第三方兼容平台。
兼容端点会在首次成功后于服务进程内缓存 30 分钟；后续对话直接走已验证路径，适用于不同的 OpenAI 兼容中转站，不依赖写死的域名规则。
代理会复用上游 HTTPS 连接，并收紧对话历史与系统上下文预算，减少重复 TLS 建连和长会话输入带来的首字延迟；外部模型的排队和推理时间仍由所选服务商决定。
代理还会标准化 CRLF SSE、NDJSON（一行一个 JSON）以及 `delta.content`、`message.content`、`choices[].text` 等常见返回形式；浏览器端使用同一解析器逐段渲染内容。
DeepSeek 服务商在未开启“深度思考”时会传递 `enable_thinking: false`，避免隐藏推理先占用输出预算和等待时间；自定义服务商不注入该特定参数。

## 功能

- SSH 连接测试与本地配置保存
- 主机列表：连接测试成功后可使用自定义主机名保存，区分 Linux/Windows；Linux 验证 SSH，Windows 可独立探测 RDP 目标而不依赖 OpenSSH，并支持批量测试、载入、WebShell、监控和受控远程桌面入口
- 连接成功后启用面板服务器文件上传（XHR 进度），也可切换“当前 SSH 主机”通过 SFTP 上传到指定远程绝对目录
- OSS 上传模式（需要后端提供 STS 临时凭证）
- xterm.js Web Shell，包含 25 秒客户端心跳和 60 秒超时
- Web Shell 支持最多 5 个并行 SSH 会话，标签切换不主动断开连接，单会话独立重连
- WebShell 支持从主机列表打开多个主机连接，在标签中显示主机名，并可导出当前终端可见缓冲区日志
- 文件目录浏览，以及图片、视频、音频和文本预览
- 暗色/亮色主题与目录历史记录
- 操作审计日志（类型/结果筛选、成功率摘要、分页与当前页 CSV 导出）、网络状态提醒、文件删除/重命名/下载、服务器监控（资源占用进度与自动刷新）和设置面板
- 登录后的管理后台：展示当前账户、会话剩余时间、面板运行状态、主机/终端摘要和审计统计；可直接刷新摘要、修改登录密码、跳转审计或安全退出
- 上传队列摘要、终端常用命令栏、文件路径导航、监控刷新倒计时，以及日志 CSV 导出与筛选重置
- 超过 100MB 的服务器上传自动采用 5MB 分片，并在会话内支持恢复
- 软件下载：连接 SSH 后自动识别 Linux 发行版、CPU 架构、包管理器与 init 系统
- 软件下载：提供 PHP、OpenJDK、Python、Node.js、Nginx、Apache、Tomcat、MySQL、PostgreSQL、MongoDB、Redis、Memcached、RabbitMQ、Kafka、ZooKeeper、Elasticsearch 和 Docker 的版本目录
- 软件下载：新增 LNMP、LAMP、LAPP、LNTP、LATP 组合方案，可选择发行版稳定版或常用长期支持版本矩阵；逐组件执行发行版/架构预检、安装和可用性验证，失败时停止后续步骤且不自动删除已有软件
- 云原生：提供固定版本 K3s 单节点方案，校验 root、systemd、CPU/内存，下载对应 tag 的官方安装器并等待节点进入 Ready；多节点控制面部署不在本次范围内
- 软件下载：支持发行版推荐版以及常见新旧版本；优先查询目标服务器仓库并锁定二进制包，仓库无包时按当前发行版、架构和官网索引探测 Node.js、OpenJDK、Tomcat、Docker 官方二进制，RHEL 系 Nginx 使用 nginx.org 签名仓库回退，其余没有可验证来源时阻止安装
- 软件下载：可指定 Linux 绝对工作目录，目录不存在时自动创建，安装过程通过鉴权 WebSocket 实时输出
- 软件下载：已安装组件可点击“一键删除”，发行版包先停止服务再由包管理器卸载，官网独立二进制按安装记录清理运行目录与缓存，均保留工作目录和审计日志
- 软件下载：安装或删除失败、连接中断和登录态变化都会自动释放操作锁，下一次环境预检、安装或删除无需刷新页面即可继续
- 软件下载：顶部“当前服务器”选择器展示已保存主机，可在多台已测试主机之间切换；切换时自动重新测试 SSH 并刷新目标仓库兼容性
- 软件下载：RHEL 系发行版仓库缺少 Nginx 时，发行版推荐版会经过 nginx.org 官方签名仓库回退安装；Node.js、OpenJDK、Tomcat、Docker 的回退会把官网二进制缓存、解包和运行文件放入所选工作目录，并记录实际来源
- 监控页按主机维护最近 30 个采样点，以六项圆环指标和 CPU、内存、磁盘、网络四张独立指数平滑曲线实时展示资源变化；网络图同时展示入站与出站速率，悬停曲线可查看采样时间和详细数值。生产环境可接入 Prometheus + node_exporter/windows_exporter，未配置时回退 SSH 实时采样
- 审计日志统一显示标准 IPv4 地址，WebShell 从主机列表打开时会在可见布局完成后自适应终端尺寸
- 软件下载页连接状态优先显示主机列表中的自定义主机名，不再直接展示 IP 地址

## 主机列表与实时监控

在“连接”页完成一次 SSH 测试后，填写主机名并点击“保存到主机列表”。主机凭据保存在浏览器本地存储中，密码和私钥使用面板主密码派生的 AES-GCM 密钥加密；列表只展示安全字段。保存后的主机可以单独或批量测试，也可以直接载入连接表单、打开独立 WebShell 标签或切换到该主机的监控视图。

监控视图每 10 秒采集一次 CPU、内存、磁盘、负载、进程数、运行时间和网卡收发字节计数，并按主机保留最近 30 个采样点。底部趋势区使用四张与系统卡片风格一致的独立图表：CPU、内存和磁盘以百分比绘制，网络将累计字节计数按采样间隔换算为入站/出站 B/s，并自动缩放纵轴。没有保存主机时，监控仍会使用当前已验证的连接。

## 软件下载

1. 在“连接”页填写 SSH 配置并点击“测试连接”。
2. 打开“软件下载”并选择组件；系统会扫描目标服务器仓库，自动禁用当前不可安装的版本。
3. 选择可用版本和安装工作目录。
4. 可先点击“环境预检”，或直接点击“一键安装”（安装流仍会自动执行完整预检）。
5. 页面实时显示系统识别、仓库解析、依赖安装、服务启动和版本验证输出。

默认的“发行版推荐版”由服务器自身软件仓库选择稳定二进制版本。明确版本会锁定目标仓库实际提供的匹配包；仓库无包时，Node.js、OpenJDK、Tomcat、Docker 会按当前架构探测官网二进制，RHEL 系 Nginx 推荐版探测 nginx.org 签名仓库，探测失败则在预检结果中说明原因并阻止安装。发行版包的可执行文件与服务文件仍由 `apt`、`dnf`、`yum`、`zypper`、`apk` 或 `pacman` 安装到标准位置；官网独立运行时使用自定义目录下的 `packages/`、`unpack/`、`runtime/`，并保存 `install-info.txt` 安装记录和运行日志目录。

当前安装任务要求 SSH 用户为 `root`，并支持 `amd64` 与 `arm64`。官网回退仅覆盖已登记的官方端点，Node.js、OpenJDK、Tomcat、Docker 排除 Alpine；预检发现不支持的包管理器、架构或软件包时会停止，不会执行安装命令。Pacman 同步仓库无法可靠锁定历史版本，因此只开放“发行版推荐版”。安装脚本不使用远程 `curl | sh`，Node.js 下载会校验 SHA256，其余端点也会校验架构、归档解包和运行时版本。

接口：

- `GET /api/software/catalog`：软件与版本目录
- `POST /api/test-connections`：在受保护的批量任务中并发测试最多 50 台已保存主机
- `POST /api/software/compatibility`：一次 SSH 探测当前组件在目标仓库中的可用版本
- `POST /api/software/preflight`：SSH 环境、仓库版本和安装计划预检
- `/ws/software-install`：使用一次性 WebSocket ticket 的流式安装通道

详细兼容策略与扩展说明见 [`docs/software-installer.md`](docs/software-installer.md)。
安全边界、连接票据、上传配额和 STS 配置见 [`docs/security-hardening.md`](docs/security-hardening.md)。

## OSS 配置

生产环境请将真实短期 STS 服务接入 `GET /api/sts-token`。接口只接受 `ALIYUN_STS_ACCESS_KEY_ID`、`ALIYUN_STS_ACCESS_KEY_SECRET`、`ALIYUN_STS_SECURITY_TOKEN`、`ALIYUN_STS_EXPIRES_AT` 及 bucket/region 配置，不会把长期 `ALIYUN_SK` 返回浏览器；未配置时返回 `503`。

## 安全与日志

接口按 IP 限流：登录每分钟 10 次、SSH 测试 5 次、上传 20 次、软件兼容性/预检合计 20 次；同一面板用户最多并发 2 个 SSH 探测请求。审计日志保存在 `server/logs/YYYY-MM-DD.log`，格式为 JSON Lines。不要将 `PANEL_AUTH_PASSWORD`、`PANEL_JWT_SECRET` 或云端密钥写入代码或提交到仓库。

## 验证

```powershell
node --check server/server.js
Get-ChildItem .\\js\\*.js | ForEach-Object { node --check $_.FullName }
Set-Location server
npm.cmd test
```

### 已执行的 2.10.10 集成验证

- CentOS 7 / x86_64 / yum 环境识别通过
- Redis 发行版推荐版依赖解析、二进制安装、systemd 启用和版本输出通过
- Redis 重复安装幂等验证通过
- Redis 明确选择仓库不存在的 7.4 版本时，预检正确阻止安装
- Redis 兼容性接口在 CentOS 7 实时返回推荐版可用，并将仓库不存在的新旧分支标记为不可用
- 本地单元测试覆盖 Node.js 官网二进制回退的版本/架构探测、安装脚本和安全卸载计划；真实服务器官网二进制安装未执行
- 远端 `redis-cli PING` 返回 `PONG`，服务状态为 `active`
- Memcached 发行版推荐版通过面板鉴权 API 和安装 WebSocket 完成真实安装，服务状态为 `active`
- Memcached RPM 与仓库元数据写入所选工作目录的 `packages/`，`install-info.txt` 生成通过

本次兼容性回归还覆盖 apt、dnf、yum、zypper、apk、pacman 六类主流 Linux 包管理器；官网二进制白名单新增 Apache Kafka、Apache ZooKeeper、Elasticsearch 和满足 glibc 2.28+ 的 MySQL Community Generic Linux。官网归档仅在目标系统/架构索引探测成功后启用，Kafka 与 ZooKeeper 安装时校验 SHA512，MySQL 校验 MD5，探测失败会明确阻止安装而不会执行未知脚本。

### V1.8 WebShell connection reliability

Per-tab lifecycle state, fresh-ticket reconnect (1s/2s/5s, three attempts), offline-aware recovery, SSH keepalive, bounded PTY resize and metadata-only SSH session history are included.

### V2.0 Modular server operations panel

V2.0 introduces a lightweight internal panel framework for individuals and small teams. `PanelRouter`, `PanelModuleRegistry`, `HostContext`, the shared Header Host selector and shared UI state helpers provide a stable extension seam while retaining the existing backend, SQLite schema, credentials, tickets and WebSocket contracts. See [`docs/v2.0-modular-panel.md`](docs/v2.0-modular-panel.md).

### 3.0.4 production acceptance

The production deployment and verification record is available at [`docs/v3.0.4-production-acceptance.md`](docs/v3.0.4-production-acceptance.md).
