# 设置

「设置」左侧按分区排列。普通用户看到个人相关的分区，管理员还能看到「系统」和「高级」。

## 设置 {#settings}

常用的入口：

- 改密码、开两步验证 →「我的账号」
- 加通知渠道 →「通知」
- 地址白名单、密码策略 →「安全」
- 面板证书、面板备份、升级与回滚 →「系统」

## 我的账号 {#settings-account}

个人资料、修改密码、两步验证（用手机验证器扫码）、登录设备（可以下线其他设备）、API 令牌（给脚本或外部 AI 客户端用，可设到期时间和权限范围）。

## 常规 {#settings-general}

默认目录、提示时长、登录后打开的页面和时间格式。

## 外观 {#settings-appearance}

主题（浅色 / 深色）、语言（中文 / English）、主题色、文字大小、界面密度和动画。

## 终端 {#settings-terminal}

Web 终端的字体、配色、光标、滚动缓冲和复制粘贴行为。

## 成员与权限 {#settings-members}

与「用户」页相同：账号、角色和主机授权，见《安全、审计与用户 · 用户》。

## 凭据 {#settings-credentials}

保存的主机 SSH 凭据、数据库账号和 AI 服务密钥。全部加密保存，保存后不再显示明文，只能替换或删除。

## 通知 {#settings-notifications}

把任务结果、告警和安全事件推送出去。

- **渠道**：钉钉、企业微信、飞书（机器人地址 + 签名密钥）、邮件（SMTP）、Telegram、Bark、ntfy、Gotify、Server 酱、通用 Webhook。密钥加密保存。
- 每个渠道选订阅的**事件**（任务失败、告警触发、告警恢复……）和最低**级别**。短信、电话这类强提醒渠道建议只收严重告警；恢复通知总会送达。
- **保存并测试**：保存后对还没测过的渠道各发一条测试消息。地址或密钥改过的渠道会重新标为"未测试"。
- **备用渠道**：把一个渠道设为备用，其他渠道重试后仍发不出去的消息会转给它，并注明哪个渠道、为什么失败。
- **免打扰时段**：这段时间只发送严重告警和测试消息，可以跨午夜（如 22:00—07:00）。
- 渠道连续失败时，总览和告警中心会提醒管理员。

## 安全 {#settings-security}

- 密码策略、登录失败锁定、空闲自动退出。
- **地址白名单**：只允许名单内的 IP 打开登录页，名单外一律返回 404。
- **安全入口**：给登录页换一个只有你知道的路径。
- **登录页**：公告、备案号、主题，以及「允许扫码登录」（默认关闭；初始化时选「团队使用」会打开）。
- 把自己挡在外面时：在服务器上执行 `server-panel-admin allow-all-addresses`。

## 系统 {#settings-system}

管理员专用：

- **首次设置向导**：随时重新打开。
- **授权**：见下面的「授权」。
- **运行信息**：对外地址、Relay（Agent 在面板端口不通时经 443 连接）、端口映射范围、配置导入导出。
- **面板访问与 HTTPS**：查看证书指纹，上传证书，或用 DNS 验证自动申请 Let's Encrypt 证书（到期前 30 天自动续期）；浏览器跳转到 HTTPS。
- **面板数据备份**：每日自动备份，立即备份，加密下载；桌面客户端可以每天自动把加密的备份保存到自己的电脑。见《备份与恢复》。
- **面板迁移**：见《迁移到新服务器》。
- **面板更新**：更新通道、更新源、检查更新与一键升级。见《升级与回滚》。
- **版本与回滚**：服务器上保留的版本，一键回滚。
- **面板日志**：按级别和关键字过滤面板最近的日志，可以跟随刷新。
- **面板自检与诊断包**：数据库、Prometheus、磁盘、内存、Agent 连接、证书的只读检查；诊断包会隐去密码和密钥。
- **升级自检**：上次升级后每台主机的检查结果。

## 授权 {#settings-license}

面板不需要授权就能完整使用：没有授权时是**免费版**，主机、用户数量不限，所有功能可用。授权文件只标明版本（个人版、专业版或企业版）、授权给谁和有效期。

- **导入**：「设置 → 系统 → 授权」点「导入授权文件」，粘贴授权内容（以 `SPL1.` 开头）或选择 `.lic` 文件，点「安装」。面板用内置的公钥离线校验签名，不联网；内容被改过或不是为本面板签发的文件会被拒绝。已经过期的授权不能导入。
- **查看**：授权给、版本、有效期和剩余天数、授权编号、签发时间、数量限制。剩 30 天以内会提示。
- **到期**：到期后面板按免费版运行，功能不受影响，卡片上会说明。
- **更换和移除**：导入新文件会替换旧的；「移除授权」后面板回到免费版。导入和移除都记在审计日志里。

Licence: the panel works fully without one (free edition: no host, user or feature limits). A licence file states the edition, who it is licensed to and how long it runs. Install it in Settings → System → Licence by pasting it or picking the .lic file; the signature is checked offline. When it expires the panel runs as the free edition and nothing is locked.

## AI 服务 {#settings-ai}

AI 接入（接口地址和密钥）、所有用户的默认模型、单次任务的最大步数、最近 30 天用量。

**数据外发**：说明哪些内容会发给模型；默认隐藏密码、密钥、令牌、连接串密码和私钥（只作用于对话内容，不影响模型设置和工具定义），也可以把 IP 地址换成固定的别名。

## 高级 {#settings-advanced}

管理员专用的扩展和诊断入口。

**模块**：Kubernetes、虚拟机实验室、AI 与扩展（MCP）和插件中心这四个大模块默认关闭，由管理员在这里逐个打开。开关对整个面板生效，保存在服务器上，所有设备和桌面客户端看到的一样；所有登录账号都能读取，只有管理员能修改（`GET` / `PUT /api/v8/settings/modules`）。从旧版本升级时，面板第一次启动会看已有数据：已经加过 Kubernetes 集群、建过虚拟机或装过插件的，对应模块自动保持打开，之后以管理员的设置为准。

关闭只影响界面：模块不出现在导航、搜索、命令面板、快捷操作和仪表盘链接里；直接打开它的地址会看到「模块已关闭」的提示，管理员可以在提示里直接打开。**关闭的模块服务端接口照常工作**，数据、任务、集群连接、虚拟机和已安装的插件都保留，脚本、Agent 和外部 AI 调用它们的接口不受影响；需要停用功能本身时请用各模块自己的设置或权限。

Modules: Kubernetes, VM lab, AI & extensions (MCP) and Plugins are off by default and an administrator turns each on here. The switch is panel-wide and stored on the server. On the first start after an upgrade, a module the panel already uses (a Kubernetes cluster, a VM, an installed plugin) stays on. Turning a module off only hides it in the interface; its server-side APIs keep working and its data is kept.

## 关于 {#settings-about}

产品版本、更新记录。
