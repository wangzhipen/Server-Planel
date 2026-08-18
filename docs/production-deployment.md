# Server Panel V4 生产部署

## 前置要求

- 生产运行时是 `cmd/panel` 编译出的 Go V4 二进制；容器构建阶段使用 Go，运行阶段不需要 Node.js。
- Go 面板以 HTTP/WS 提供服务，不需要 TLS 证书。公网部署必须由受信任的 HTTPS/WSS 网关或负载均衡器终止 TLS，且不能把裸 HTTP/WS 面板端口公开给不可信网络。
- 通过可信渠道取得每台 SSH 主机的 SHA-256 指纹。
- 将上传、审计日志和认证文件放在发布目录之外并纳入备份。

复制 `.env.production.example` 为部署机上的 `.env.production`，替换全部占位值。凭据加密密钥必须是随机的 32 字节密钥；不要把真实环境文件、密码或长期云密钥提交到仓库。

## Docker Compose

1. 准备 `.env.production`，填写凭据加密密钥、SSH Host 指纹和按需启用的 AI 配置。
2. 执行 `docker compose -f docker-compose.production.yml config` 检查配置。
3. 执行 `docker compose -f docker-compose.production.yml up -d --build`。
4. 访问 `/health`，应返回 HTTP 200 和版本 `v4`。

容器以非 root 用户运行，根文件系统只读；V4 SQLite 数据存放在持久卷中。Nginx 负责登录限流、传输代理和 WebSocket 升级。旧 Node 后端不参与容器启动。若外部网关终止 TLS 并直接代理到 Go 面板，必须将该网关的精确来源 CIDR 写入 `PANEL_V4_TRUSTED_PROXY_CIDRS`；只有这些来源的 `X-Forwarded-Proto: https` 会使会话 Cookie 带 `Secure` 属性，伪造头会被忽略。

## systemd + Nginx

1. 创建系统用户 `server-panel`，并准备包含 `server-panel-v4`、`panelctl`、`css/` 和 `web/static/` 的 `/opt/server-panel/current` 发布路径。
2. 创建 `/var/lib/server-panel/uploads`、`/var/log/server-panel` 和 `/etc/server-panel`，属主设为 `server-panel`。
3. 将 `deploy/systemd/server-panel.service` 安装为 systemd 服务，将环境变量写入权限为 `0600` 的 `/etc/server-panel.env`。
4. 将 `deploy/nginx/server-panel.conf` 安装到 Nginx 配置目录，并将代理上游从容器名 `panel` 调整为 `127.0.0.1:3000`。
5. 先运行 `nginx -t`，再加载 Nginx 和启动面板服务。

现有 Agent 的 HTTP/WS 迁移必须重新执行对应安装器，但不需要重新 enrollment：安装器先校验并替换 Agent 二进制，再调用 `update-panel-url` 保留原 `Agent ID`、`Host ID` 和 credential，仅更新面板 URL 并移除旧 TLS 配置字段。Windows 迁移会按正常流程触发一次 UAC；Linux 迁移以 root 执行现有安装器。

systemd 模板启用了只读系统目录、私有临时目录、禁止提权、内核保护和写目录白名单。若现有安装以 root 运行，应先验证目录权限再切换用户。

## 验收清单

- `/health` 返回 HTTP 200，版本为 `v4`；生产流量经受信任 HTTPS/WSS 网关或内网 HTTP Nginx 到 Go V4 上游。验证网关来源 CIDR 已配置，外部 HTTPS 登录得到 `Secure; HttpOnly; SameSite=Strict` Cookie，直接伪造 `X-Forwarded-Proto` 不会改变 Cookie 属性。
- 首次部署使用本地 `panelctl admin create --db /var/lib/server-panel/data/v4-panel.db --username <name>` 创建管理员，密码通过标准输入提供。
- 确认 Agent 注册仅接受一次性 token，未授权账号和 Host 均被拒绝。
- 使用错误密码后确认登录失败，正确登录后可打开 Go V4 面板。
- 测试一台已登记指纹的 SSH 主机；未登记指纹的主机必须被拒绝。
- 通过 Agent 文件通道验证列出、上传、下载、校验和传输恢复；Direct 文件通道必须配置 Host 级允许根目录。
- 打开 Agent/Direct Shell，验证新建、断开、清屏、复制、重连和全屏；断网后错误现场应保留。
- 验证 CPU、内存、磁盘和网络第二采样点，悬停图表应显示时间和详细数值。
- 配置 Prometheus 时验证 node_exporter 目标为 UP、查询返回真实网络速率；未配置时确认页面明确使用 SSH 采样。
- VMware 虚拟机使用客体 IP/DNS 与 SSH/RDP 凭据接入；将主机环境设为“VMware 虚拟机”，监控后端选择 Prometheus 时确认对应 node_exporter/windows_exporter target 为 UP。面板当前不保存 vCenter/ESXi 管理账号，也不执行虚拟机生命周期操作。
- Windows Home 仅验收受保护的 VNC；RDP 只有在具备合法 Pro/Server 目标和专用浏览器渲染器时才可执行，不能把 RDP 当作 VNC 发送。
- 审计、告警、AI Provider 和软件任务按各自 V4 API 验收；Provider 未配置时 AI 必须失败关闭。
- 执行软件环境预检；生产业务服务器上不要直接进行未经维护窗口批准的安装或删除。

## 发布与回滚

每次发布使用新的不可变目录或容器镜像，不覆盖上一版本。健康检查通过后再切换流量；失败时把 systemd 的 `current` 链接或 Compose 镜像恢复到上一版本并重新加载服务。上传、日志和认证目录始终独立于发布目录，因此回滚代码不会回滚或丢失业务数据。
