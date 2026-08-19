# V4 HTTP-only panel transport

本轮彻底移除面板证书状态依赖：

- Go Panel 只监听 HTTP，不读取 TLS 请求状态、`X-Forwarded-Proto` 或证书配置。
- 登录和退出 Cookie 固定为 HTTP 兼容属性，不因代理头改变 `Secure` 状态。
- Windows Agent 安装命令固定生成 HTTP Panel URL，避免证书或外部 TLS 状态进入 enrollment。
- Nginx 示例不再向 Go Panel 转发协议/TLS 状态；可信代理配置仅用于审计和注册来源地址。
- 保留 Agent 显式配置 HTTPS Panel URL 到 WSS 的兼容能力，但 Panel 本身不管理证书。

验证：

- 已真实执行：`go test ./...`、`go vet ./...`、`go build ./...`、Node 全量 299 项测试。
- 已真实执行：HTTP/WSS 传输专项测试、Windows 安装命令和登录 Cookie 回归测试。
- 未执行：Windows Pro/Server RDP 实机，以及需要外部凭据的 AI Provider 连接。
