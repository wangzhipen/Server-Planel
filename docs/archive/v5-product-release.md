# Server Panel V5 面板化产品增强

## 当前分支

`feature/v5-linux-product`

V5 继续复用 V4 的 Go 控制面、现有 CSS/JS 组件和导航，不引入第二套 UI，也不改变 Agent / Direct SSH 的安全边界。

## 已接入能力

- 统一 Host Operations Executor：Agent Tunnel 与 Direct SSH 共用结构化 `OperationRequest`。
- Cron：用户 Cron、系统 Cron 的查看/创建/更新/删除/日志/立即执行；命令、计划表达式和作用域均服务端白名单校验。
- Network：网卡、IP、路由、DNS、监听端口和 TCP 连接只读采集。
- Security：SSH 配置、失败服务、监听端口和失败登录只读扫描；不会自动修改安全配置。
- Database：MySQL/MariaDB、PostgreSQL、Redis 的服务状态和版本只读探测；密码不进入请求或日志。
- Website：受控 Nginx 站点列表、配置查看、`nginx -t`、创建/更新/删除；域名、静态根目录和代理目标严格校验，不强制 HTTPS。
- App Center：WordPress、Halo、Nginx、MySQL、Redis、Nextcloud 的服务端 JSON 模板目录；部署调用现有 Docker Compose Task Center，模板路径限定在受控 Compose roots。模板文件和环境文件仍由部署管理员预置在目标主机，不由浏览器上传。
- Docker：容器操作、镜像删除、Volume 查看、Compose 基础操作；Agent / Direct SSH 模式和执行模式持久化保持不变。

## 安全设计

- 所有 API 先通过登录会话和 `HostAccessResolver`。
- 成员账号可读取授权主机；Cron、Website、服务、进程等变更操作要求管理员角色。
- Agent 端再次验证结构化请求；Direct SSH 强制 known_hosts / Host Key 回调，不支持跳过校验。
- 禁止浏览器提交任意 shell、systemctl、docker 或 nginx 命令。
- Cron 仅允许 `echo` / `date` 这类无网络、无解释器的固定探针；不接受 curl、脚本解释器或任意文件参数。计划任务源中的命令和代理字段也会按任务日志规则脱敏。
- Nginx 站点变更先写入临时文件并保留旧配置，`nginx -t` 失败时回滚；验证成功后才 reload。
- Task Center 和 Audit 继续脱敏 `password`、`token`、`credential`、`secret` 等敏感字段。
- App Center 不接收或持久化明文应用密码；需要凭据的 Compose 模板依赖目标主机已配置的服务端环境文件。

## 使用方式

1. 在服务器页面选择已授权 Linux Host。
2. 通过 `/cron`、`/network`、`/security`、`/database`、`/websites` 查看对应管理入口。
3. 通过 `/apps` 查看应用模板；部署前确保目标主机的受控 Compose root 中存在对应模板文件和所需环境文件。
4. 所有变更在任务中心查看状态和日志，审计页查看操作者、主机和结果。

## 验证状态

- 已执行：`go test ./...`、`go vet ./...`、`go build ./...`、`CGO_ENABLED=1 go test -race ./...`、`GOOS=linux GOARCH=amd64 go build ./...` 均通过；84 个前端 JS 文件逐一 `node --check` 通过；`git diff --cached --check` 无空白错误。
- 未执行：Linux Agent/Direct SSH 双模式和真实浏览器验收。
- 环境限制：真实 SSH 主机需要先确认当前 Host Key；在指纹不一致时系统会拒绝连接，不会绕过校验或自动安装 Docker。
- 新入口从“主机操作”页的 Linux 管理中心链接进入，继续复用现有 10 项主导航，未另起一套 UI 导航。

## 后续产品化工作

文件预览/编辑/压缩、软件升级/重装、数据库备份恢复、SSL 证书生命周期和 Dashboard 跨模块聚合应继续沿用同一 Executor/Task/Audit seam，逐个垂直切片验收后再进入 V5.0.0 合并。
