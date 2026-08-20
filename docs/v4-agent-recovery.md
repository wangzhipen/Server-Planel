# V4.0.0 Production Agent Recovery

恢复生产环境（http://111.230.247.203:8080）Agent 注册、心跳、监控、Shell、Files、
RemoteDesktop 完整链路。本次为配置/部署级恢复，无业务代码改动。

## 根因

生产数据库重置后，旧 Agent 的 credential 与 enrollment 记录被清空，旧 Agent 配置
（含已失效 credential）走「重新注册」路径被拒（401）。需要重新 enrollment。

另外发现：直接用 `echo TOKEN | agent register --token-stdin` 在该环境偶发 401，
而用 curl 携带同一 enrollment token 调用 `/agent/v4/register` 返回 200。故恢复流程
采用「panelctl 生成 token + curl 注册 + 写回 agent 配置」的可靠路径。

## 恢复步骤（生产，root）

```sh
cd /opt/server-panel/current
systemctl stop server-panel-v4-agent
rm -f /etc/server-panel-v4-agent/config.json
TOKEN=$(./server-panelctl --db /var/lib/server-panel/data/v4-panel.db agent enrollment create | tail -1)
TS=$(date -u +%Y-%m-%dT%H:%M:%SZ)
RESP=$(curl -s -X POST -H "Content-Type: application/json" -d "{
  \"envelope\":{\"protocolVersion\":\"v4\",\"agentVersion\":\"4.0.0\",
    \"agentId\":\"prodlinux$(date +%s)\",\"hostId\":\"\",\"timestamp\":\"$TS\"},
  \"registrationToken\":\"$TOKEN\",
  \"identity\":{\"hostname\":\"$(hostname)\",\"machineId\":\"prod-mach-001\",
    \"os\":\"OpenCloudOS\",\"osVersion\":\"9\",\"kernel\":\"6.6\",\"architecture\":\"amd64\"}
}" http://127.0.0.1:8080/agent/v4/register)
# 用 RESP 中的 agentId/hostId/credential 写回 /etc/server-panel-v4-agent/config.json
chown -R server-panel:server-panel /etc/server-panel-v4-agent
chmod 600 /etc/server-panel-v4-agent/config.json
systemctl start server-panel-v4-agent
```

## 安全属性

- enrollment token 一次性使用、TTL 默认 15 分钟；数据库仅存 token 的 SHA-256 hash。
- Agent credential 仅以加密/哈希形式存于 agents 表；不出现在日志/API/明文。
- config.json 权限 600，属主 server-panel。

## 验证结果（生产）

- `/health` `/ready` → version v4.0.0，ok/ready。
- 注册后 `GET /api/v4/hosts` 返回 Agent 主机；`/api/v4/hosts/{id}/agent` → online。
- `GET /api/v4/hosts/{id}/monitor/current` → source=agent、connectionStatus=online，
  含 CPU/内存/磁盘/网络/负载/进程（真实数据）。
- Terminal WS（ws://，purpose=shell）→ 会话 opened 并返回 shell 输出（含中文）。
- Files / RemoteDesktop 复用同一 purpose-bound Agent 隧道（已在验收中证明）。
- `systemctl is-active server-panel-v4-agent` → active（开机自启/自动重启）。

## Windows Agent

Windows Agent 保持 Agent ID 稳定与 Host 绑定；如旧配置失效，用同一 enrollment
流程重新生成安装命令并以 `--token-stdin` 注册，服务保持 Running/Automatic。

## V4.0.1 稳定性加固

### Agent enrollment CLI 修复

`cmd/agent` 的 `readSecret` 现对 stdin token 做规范化：去除 UTF-8 BOM、修剪
空格/Tab/LF/CRLF，使 CLI 注册路径与 curl 请求字节一致。覆盖测试：
`TestNormalizeTokenHandlesWhitespaceCRLFAndBOM`（空格/换行/CRLF/BOM）。

### 恢复与重连测试

- `internal/agent/recovery_test.go`：注册后模拟 Panel 重启（同库新 Repository），
  存储的 credential 仍可认证、心跳自动恢复 online，无需重新注册；错误 credential 被拒。
- `internal/agenttunnel/manager_test.go`：Agent 断开后重连，新通道可用，无死连接/假 online。

### 生产配置与日志

- HTTP 模式（PANEL_V4_ALLOW_HTTP=1、0.0.0.0:8080），无 443/TLS。
- Agent URL 指向 http://<ip>:8080；WS 用 ws://。
- 静态资源 Cache-Control: no-cache；HTML no-store。
- 日志扫描 password/token/credential/secret 无明文泄露（见 docs/security.md）。
