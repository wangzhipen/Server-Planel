# 3.0.0 安全与可靠性基线

## 连接与传输

- V4 Go 面板监听 HTTP/WS，不加载、不生成也不要求 TLS 证书、私钥、CA 文件或 SPKI 固定值。生产 HTTPS/WSS 由受控反向代理终止；仅来自 `PANEL_V4_TRUSTED_PROXY_CIDRS` 的 `X-Forwarded-Proto` 才能启用 Secure Cookie 和浏览器 WSS。面板 HTTP/WS 上游不得暴露给不可信网络。
- 生产环境默认强制 SSH 主机指纹校验；通过 `SSH_HOST_KEY_FINGERPRINTS` 配置指纹。开发环境可设置 `REQUIRE_SSH_HOST_KEY=true` 提前启用同一策略。
- 连接测试成功后签发 15 分钟内存连接票据。票据同时绑定登录用户、目标主机和已验证能力：SSH 票据可用于 WebShell/SFTP，RDP 票据只可用于远程桌面，二者不能互换。远程操作不信任前端修改的凭据。

## 文件与上传

- 项目根目录不再作为静态目录暴露，只开放前端 `index.html`、`/css` 和 `/js`。
- 上传文件通过鉴权 API 访问，文件预览限制为安全文本/媒体类型，HTML/SVG 不作为页面执行。
- 浏览器端保存的主机列表按面板登录用户名分桶；退出登录会清空内存 SSH 凭据、主密码、连接票据、AI API Key、AI 对话、监控摘要和现有 WebSocket 会话。
- 登出会递增会话代际并中止进行中的 HTTP/XHR/OSS/AI 请求，异步监控、软件安装和分片续传在代际变化后停止更新；连接失效或切换主机时会清空旧监控采样。
- 删除接口拒绝空路径、根目录和路径穿越；本地/远程单次上传总大小限制为 10GB，采用流式累计计数，超限时不会继续落盘，临时文件定期清理。
- 分片任务限制为 2048 片，并校验合并后的文件大小。

## OSS

`/api/sts-token` 只接受外部 STS 服务签发的短期凭据及明确过期时间，不返回长期 `ALIYUN_SK`。需要配置：

`ALIYUN_STS_ACCESS_KEY_ID`、`ALIYUN_STS_ACCESS_KEY_SECRET`、`ALIYUN_STS_SECURITY_TOKEN`、`ALIYUN_STS_EXPIRES_AT`、`ALIYUN_OSS_BUCKET`、`ALIYUN_OSS_REGION`。

## 软件安装

当目标发行版仓库无法解析选定版本时，兼容性检查会按软件白名单探测官方二进制端点：Node.js、OpenJDK、Tomcat、Docker 必须匹配 amd64/arm64（排除 Alpine），Nginx 仅允许已签名的 nginx.org RHEL 仓库；探测不到真实资源仍将版本标记为不可用。Node.js 还会校验 SHA256，所有来源都会写入安装记录，避免把未知版本伪装成官方回退。
