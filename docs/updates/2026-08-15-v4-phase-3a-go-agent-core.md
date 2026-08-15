# V4 Phase 3A Go Agent Core

## Delivered

- Added a versioned `/agent/v4` HTTPS protocol for registration, heartbeat, and metrics. Every request carries protocol version, agent version, Agent ID, Host ID, and RFC3339 timestamp.
- Added one-time, host-bound registration tokens with a fifteen-minute default lifetime. SQLite stores only SHA-256 token and credential hashes. Token replay, expiry, wrong host, disabled hosts, and invalid Agent credentials are rejected.
- Added Agent liveness derived from the persisted heartbeat timestamp. A restarted Panel derives `offline` after sixty seconds and returns to `online` on the next authenticated heartbeat.
- Added the Linux `server-panel-agent` command and systemd installer. Registration reads the one-time token through stdin and persists only the Panel-issued credential in `/etc/server-panel-agent/config.json` with mode `0600`; its parent directory uses mode `0700`.
- Agent HTTPS uses normal CA verification by default, with an optional CA file or SHA-256 SPKI pin. Insecure TLS bypass is not implemented.
- Added Linux CPU, memory, swap, disk, disk I/O, network, load, uptime, process count and process-top collection. The payload is normalized by the existing `MonitoringSample` path; Agent monitoring uses the existing Current and History endpoints and never falls back to Direct SSH.

## Operations

Build the Linux binary with `GOOS=linux GOARCH=amd64 go build -o server-panel-agent ./cmd/agent`. An administrator creates a registration token from the protected host endpoint, then runs `PANEL_URL=... HOST_ID=... AGENT_ID=... ./deploy/agent/install-linux.sh ./server-panel-agent` on the target. The installer prompts for the one-time token without echoing it and enables `server-panel-agent.service`.

Status and logs use `systemctl status server-panel-agent` and `journalctl -u server-panel-agent -f`. Restart uses `systemctl restart server-panel-agent`. Uninstall is deliberately a manual, confirmed operation and is not automated by this repository.

## Validation Boundaries

- Unit and package tests cover token hashing, TTL, replay, host binding, invalid credential, offline/reconnect, Agent sample routing, and HTTPS configuration validation.
- No VMware installation was performed in this isolated V4 worktree: a V4 HTTPS panel reachable from the VMware host must be provisioned first. Therefore Linux registration/online/offline/metrics is not marked as a real-host acceptance result here.
