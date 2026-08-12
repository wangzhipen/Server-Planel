# Server Panel 3.0 生产部署

## 前置要求

- 需要 Node.js 20.17 或更高版本；生产镜像使用 Node.js 20 Bookworm，以满足 SQLite 驱动的受支持运行时。
- 使用受信任的 HTTPS 证书。
- 通过可信渠道取得每台 SSH 主机的 SHA-256 指纹。
- 将上传、审计日志和认证文件放在发布目录之外并纳入备份。

复制 `.env.production.example` 为部署机上的 `.env.production`，替换全部占位值。JWT 密钥至少 32 个随机字符，登录密码至少 12 个字符。不要把真实环境文件、证书或长期云密钥提交到仓库。

## Docker Compose

1. 把证书放入 `deploy/certs/fullchain.pem` 和 `deploy/certs/privkey.pem`。
2. 准备 `.env.production`，其中 `CORS_ORIGIN` 使用面板真实 HTTPS 地址。
3. 执行 `docker compose -f docker-compose.production.yml config` 检查配置。
4. 执行 `docker compose -f docker-compose.production.yml up -d --build`。
5. 访问 `/api/ready`，应返回 HTTP 200 和版本 `3.0.2`。

容器以非 root 用户运行，根文件系统只读；上传、日志和认证信息分别存放在持久卷中。Nginx 负责 TLS、登录限流、大文件流式代理和 WebSocket 升级。

## systemd + Nginx

1. 创建系统用户 `server-panel`，并准备 `/opt/server-panel/current` 发布路径。
2. 创建 `/var/lib/server-panel/uploads`、`/var/log/server-panel` 和 `/etc/server-panel`，属主设为 `server-panel`。
3. 将 `deploy/systemd/server-panel.service` 安装为 systemd 服务，将环境变量写入权限为 `0600` 的 `/etc/server-panel.env`。
4. 将 `deploy/nginx/server-panel.conf` 安装到 Nginx 配置目录，并将代理上游从容器名 `panel` 调整为 `127.0.0.1:3000`。
5. 先运行 `nginx -t`，再加载 Nginx 和启动面板服务。

systemd 模板启用了只读系统目录、私有临时目录、禁止提权、内核保护和写目录白名单。若现有安装以 root 运行，应先验证目录权限再切换用户。

## 验收清单

- `/api/health` 和 `/api/ready` 均返回 HTTP 200，版本为 `3.0.2`。
- 使用 `PANEL_ADMIN_USERS` 明确管理员白名单；确认不存在注册入口，非管理员角色 Token 被拒绝。
- 管理后台“生产就绪检查”没有阻塞项。
- 使用错误密码触发登录限流，正确登录后可打开后台。
- 测试一台已登记指纹的 SSH 主机；未登记指纹的主机必须被拒绝。
- 上传普通文件后，文件工作区不显示 `.chunks`、`.remote-upload-temp` 或 `.gitkeep`。
- 打开 WebShell，验证新建、断开、清屏、复制、重连和全屏；断网后错误现场应保留。
- 验证 CPU、内存、磁盘和网络第二采样点，悬停图表应显示时间和详细数值。
- 配置 Prometheus 时验证 node_exporter 目标为 UP、查询返回真实网络速率；未配置时确认页面明确使用 SSH 采样。
- VMware 虚拟机使用客体 IP/DNS 与 SSH/RDP 凭据接入；将主机环境设为“VMware 虚拟机”，监控后端选择 Prometheus 时确认对应 node_exporter/windows_exporter target 为 UP。面板当前不保存 vCenter/ESXi 管理账号，也不执行虚拟机生命周期操作。
- 配置 Guacamole 时验证 HTTPS、RDP/VNC 连接模板和会话审计；确认浏览器 URL 中不存在密码、私钥或面板 JWT。
- Windows 非标准 RDP 端口应在主机连接表单中明确填写；验证 RDP 票据不能用于 WebShell 或远程 SFTP。
- 查看 LNMP/LAMP/LAPP/LNTP/LATP 部署清单；仅在维护窗口执行。组合部署必须看到真实服务 active、Web 配置检查和数据库 readiness 均通过；K3s 单节点验收必须看到 systemd active 与节点 Ready。
- 执行一次软件环境预检；生产业务服务器上不要直接进行未经维护窗口批准的安装或删除。

## 发布与回滚

每次发布使用新的不可变目录或容器镜像，不覆盖上一版本。健康检查通过后再切换流量；失败时把 systemd 的 `current` 链接或 Compose 镜像恢复到上一版本并重新加载服务。上传、日志和认证目录始终独立于发布目录，因此回滚代码不会回滚或丢失业务数据。
