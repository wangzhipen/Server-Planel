# Server Panel v4.0.0 Release Notes

Release tag: `v4.0.0` (commit `9229acc`, productized on top of the final acceptance).

Server Panel v4.0.0 is the first productized release of the Go control plane.
It freezes the feature set that passed live acceptance on a real estate
(Windows host + Linux VMware agent + Direct SSH host) and packages it with
production deployment, systemd, and configuration tooling.

## What is included

- Single Go backend (`server-panel-v4`) serving the production UI, all APIs,
  and the HTTP/WS transport. No Node runtime is required at run time.
- Nine formal pages: 服务器 / 终端 / 监控 / 文件 / 上传 / 软件 / 主机操作 /
  审计日志 / 设置, plus Login and Remote Desktop, rendered from server-owned
  auth and Host state.
- Agent channel: Linux and Windows agents with enrollment, heartbeat,
  purpose-bound tunnels (shell / powershell / file / operations / software /
  vnc / rdp), and recovery without re-enrollment.
- Direct SSH/SFTP channel with strict known-hosts or pinned fingerprints and
  server-owned roots.
- Monitoring (current + 1h/6h/24h/7d history), Terminal (PTY + xterm), Files,
  resumable cross-host Transfer with SHA-256, Software deployment, Host
  Operations, Alerts, Audit, and an AI assistant (fail-closed without a key).

## Feature parity

See `docs/v4-complete-goal.md` for the full acceptance matrix. Summary:
132 PASS, 0 FAIL, 2 ENVIRONMENT NOT AVAILABLE
(Windows Pro/Server RDP target; AI real streaming without an API key).

## Test results

- `go build ./...`, `go vet ./...`, `go test ./...` — clean.
- `CGO_ENABLED=1 go test -race ./...` — clean on web/transfer/alerts.
- `node --check` on all static JS — clean.
- Live acceptance harness (`build/final_acceptance*.go`) — see matrix above.

## Known environment limitations

- RDP desktop requires a Windows Pro/Server target; Windows Home exposes VNC
  only. On a Home-only estate RDP is reported ENVIRONMENT NOT AVAILABLE.
- AI streaming requires `PANEL_AI_*` configuration; without it the assistant
  fails closed and reports "未配置模型".
- The Go listener is HTTP/WS only; TLS must be terminated by a trusted reverse
  proxy (see `deploy/nginx/server-panel.conf`).

## Upgrading from acceptance builds

Use `deploy/upgrade.sh`. The database, `/etc/server-panel.env`, and Agent
identities are preserved. See `docs/upgrade.md`.
