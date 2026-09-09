# V8 远端破坏性操作矩阵记录（2026-09-09）

分支：`feature/v8-final-hardening`  
目标主机：`192.168.64.125`（历史只读验收主机）

## 本地可丢弃夹具（已真实执行）

- Software：安装 → 升级 → 故障 → 重试 → 卸载，SQLite 任务、日志和最终文件状态一致，PASS。
- Direct file：受控目录列表、上传、分片下载、中文重命名、删除、越界拒绝和主机切换竞态，PASS。
- Backup/App/Database：现有 Go fixture、校验、锁、恢复失败清理和任务生命周期，PASS。
- WebSocket：TCP 长断线/重连 3 周期和慢消费者压力矩阵，peers/channels 均回收，PASS，证据见 `docs/ws-long-disconnect-acceptance-2026-09-09.md`。

## 远端矩阵

本轮未对 `192.168.64.125` 执行安装、升级、启停、卸载、数据库恢复或应用删除。原因是该主机被保留为只读验收资源，当前会话没有经确认可丢弃的远端快照/隔离目录；不可逆操作不应直接落到该资源。该项状态为 **NOT_EXECUTED（外部条件）**，不是代码通过，也不是将功能错误归为环境阻塞。

待提供隔离远端后，必须逐项记录：自然语言 AI 请求、plan、Host/OS/arch/包管理器、detect、任务 ID、每步日志、服务状态、版本、端口/健康检查、React 状态、Task Center、Audit，以及失败后资源清理。Nginx 1.30.1 使用通用 source-tarball 执行器；Redis、PostgreSQL/MySQL、Node.js、Docker、Node Exporter/Prometheus/Grafana 使用同一 Catalog/Tool 链路。
