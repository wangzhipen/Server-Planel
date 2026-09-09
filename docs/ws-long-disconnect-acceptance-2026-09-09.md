# V8 WebSocket 长时断网重连专项

日期：2026-09-09  
分支：`feature/v8-final-hardening`

执行命令：

```text
go test -tags=integration ./internal/agenttunnel -run 'TestWebSocket(LongDisconnectMatrix|StressMatrix)' -count=1 -v
```

结果：**PASS**。

- Agent + Terminal purpose-bound sessions：3 个周期，每次断开保持 2 秒，3 次自动恢复。
- 长时矩阵：总耗时约 6.006 秒；断网后每周期 peers=0、channels=0。
- 重连结束：`reconnects=3`、`peers_remaining=0`、`channels_remaining=0`。
- 慢消费者压力矩阵：8 peers、32 sessions、5120 frames、4 KiB payload；累计分配约 48.97 MB，goroutines 2→3，errors=0，残留 peer/channel 均为 0。
- 断开、重连和慢消费者都复用服务端清理路径；没有遗留 session，未修改持久任务状态。

该报告只覆盖可控 TCP fixture。真实生产网络断开不在本地测试范围内；浏览器 Terminal 和 Agent 的真实网络质量仍需部署环境验收。
