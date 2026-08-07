# 服务器管理面板

原生 HTML/CSS/JavaScript 单页服务器管理面板，后端使用 Express、ssh2、WebSocket 和 multer。当前版本为 `2.1.0`，包含 JWT 鉴权、审计日志、限流、分片续传和文件管理操作。

## 启动

```powershell
cd server
npm install
$env:PANEL_AUTH_USER='your-login-name'
$env:PANEL_AUTH_PASSWORD='use-a-strong-password'
$env:PANEL_JWT_SECRET='use-a-long-random-secret'
npm start
```

浏览器访问 `http://localhost:3000`。上传文件保存在项目根目录的 `uploads/`。

远程部署时，SSH 密码加密依赖浏览器 Web Crypto API，必须通过 HTTPS 访问。配置 `TLS_KEY_PATH`、`TLS_CERT_PATH` 和 `HTTPS_PORT` 后，HTTP 端口会自动跳转至 HTTPS。

所有 `/api/*` 路由（`/api/health` 与登录接口除外）都需要登录 Token。Web Shell 使用一次性、60 秒有效的 WebSocket ticket，不会把 JWT 放入连接 URL。SSH 密码可用面板主密码经 Web Crypto AES-GCM 加密保存，主密码和解密密钥不会持久化。

登录后可在“设置”中修改面板登录密码。部署时设置 `PANEL_AUTH_FILE`（例如 `/etc/server-panel/auth.json`），新密码会以 scrypt 哈希形式保存在该文件，并优先于初始环境变量密码生效。

## 功能

- SSH 连接测试与本地配置保存
- 连接成功后启用服务器文件上传（XHR 进度）
- OSS 上传模式（需要后端提供 STS 临时凭证）
- xterm.js Web Shell，包含 25 秒客户端心跳和 60 秒超时
- Web Shell 支持最多 5 个并行 SSH 会话，标签切换不主动断开连接，单会话独立重连
- 文件目录浏览，以及图片、视频、音频和文本预览
- 暗色/亮色主题与目录历史记录
- 操作审计日志（类型/结果筛选与成功率摘要）、网络状态提醒、文件删除/重命名/下载、服务器监控（资源占用进度与自动刷新）和设置面板
- 上传队列摘要、终端常用命令栏、文件路径导航、监控刷新倒计时，以及日志 CSV 导出与筛选重置
- 超过 100MB 的服务器上传自动采用 5MB 分片，并在会话内支持恢复

## OSS 配置

生产环境请将真实 STS 服务接入 `GET /api/sts-token`。当前未配置时接口会返回 `503`，不会发放伪凭证。

## 安全与日志

接口按 IP 限流：登录每分钟 10 次、SSH 测试 5 次、上传 20 次。审计日志保存在 `server/logs/YYYY-MM-DD.log`，格式为 JSON Lines。不要将 `PANEL_AUTH_PASSWORD`、`PANEL_JWT_SECRET` 或云端密钥写入代码或提交到仓库。

## 验证

```powershell
node --check server/server.js
Get-ChildItem ..\\js\\*.js | ForEach-Object { node --check $_.FullName }
npm test
```
