# 软件安装与生命周期模块

## 目标

软件模块为已通过连接测试的 Linux 主机提供可审计的一键安装、升级、启停、
卸载和验证。软件名称、版本、包名、服务名、制品 URL 与 SHA-256 均来自
`internal/software/catalog.go`，服务端拒绝任意 Shell、未知版本和越界路径。

## 工作流

1. React 软件页通过生成式 V8 Client 读取 `GET /api/v8/software/catalog`。
2. 预检调用 `POST /api/v8/software/preflight`，由 V8 Service 检查主机授权、
   OS、架构、包管理器和 init 系统。
3. AI 通过通用 V8 MCP 工具 `software.plan` 和生命周期工具提交任务；服务端
   再次校验管理员权限、主机归属、确认字段和 L3 强确认。
4. Task Center 持久化任务、日志、事件和取消/重试状态；Direct SSH 或 Agent
   Executor 执行实际操作。
5. 安装、升级、卸载完成后必须读取主机 inventory 做后置验证；验证失败保持
   failed 并保留错误，不返回假成功。

## 安全与制品

- 目标目录必须是受限的 Linux 绝对路径，拒绝 `..`、控制符和 Shell 元字符。
- 官方 source-tarball 只允许 HTTPS，下载后校验目录登记的 SHA-256。
- Nginx 验收制品固定为 1.20.1：`https://nginx.org/download/nginx-1.20.1.tar.gz`。
- 失败、超时、端口冲突和服务健康检查失败均保留任务与日志，不会终止外部占用者。
- 密码、私钥、Provider key 和主机上下文不会写入任务日志或前端响应。

目录更新只需修改 `internal/software/catalog.go` 并运行 Catalog/Contract 门禁；
不需要新增软件专用 AI 代码。
