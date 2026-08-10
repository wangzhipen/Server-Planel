# 2.10.4 安全与可靠性修复

## 连接与传输

- 生产环境（`NODE_ENV=production`）或设置 `REQUIRE_TLS=true` 时，必须配置证书，否则拒绝启动。
- 生产环境默认强制 SSH 主机指纹校验；通过 `SSH_HOST_KEY_FINGERPRINTS` 配置指纹。开发环境可设置 `REQUIRE_SSH_HOST_KEY=true` 提前启用同一策略。
- 连接测试成功后签发 15 分钟内存连接票据。远程 SFTP 上传只能使用该票据对应的主机，不能信任前端修改的 SSH 凭据。

## 文件与上传

- 项目根目录不再作为静态目录暴露，只开放前端 `index.html`、`/css` 和 `/js`。
- 上传文件通过鉴权 API 访问，文件预览限制为安全文本/媒体类型，HTML/SVG 不作为页面执行。
- 浏览器端保存的主机列表按面板登录用户名分桶；退出登录会清空内存 SSH 凭据、主密码、连接票据和现有 WebSocket 会话。
- 登出会递增会话代际并中止进行中的 HTTP/XHR/OSS 上传，异步监控、软件安装和分片续传在代际变化后停止更新。
- 删除接口拒绝空路径、根目录和路径穿越；本地/远程单次上传总大小限制为 10GB，采用流式累计计数，超限时不会继续落盘，临时文件定期清理。
- 分片任务限制为 2048 片，并校验合并后的文件大小。

## OSS

`/api/sts-token` 只接受外部 STS 服务签发的短期凭据及明确过期时间，不返回长期 `ALIYUN_SK`。需要配置：

`ALIYUN_STS_ACCESS_KEY_ID`、`ALIYUN_STS_ACCESS_KEY_SECRET`、`ALIYUN_STS_SECURITY_TOKEN`、`ALIYUN_STS_EXPIRES_AT`、`ALIYUN_OSS_BUCKET`、`ALIYUN_OSS_REGION`。

## 软件安装

当目标发行版仓库无法解析选定版本时，兼容性检查会将版本标记为不可用并阻止安装，不再伪装成“官方回退”后安装错误版本。后续接入官方二进制源时，应同时提供 URL、架构映射、SHA256 和版本验证。
