# V4 Phase 3A Go Agent Core

> Superseded for runtime acceptance by [Phase 3A.1 Linux Agent Integration Acceptance](2026-08-15-v4-phase-3a-1-linux-agent-acceptance.md). This document records the initial implementation; the service naming and the former no-VMware validation boundary no longer apply.

## Delivered

- Added a versioned `/agent/v4` HTTPS protocol for registration, heartbeat, and metrics. Every request carries protocol version, agent version, Agent ID, Host ID, and RFC3339 timestamp.
- Added one-time, host-bound registration tokens with a fifteen-minute default lifetime. SQLite stores only SHA-256 token and credential hashes. Token replay, expiry, wrong host, disabled hosts, and invalid Agent credentials are rejected.
- Added Agent liveness derived from the persisted heartbeat timestamp. A restarted Panel derives `offline` after sixty seconds and returns to `online` on the next authenticated heartbeat.
- Added the Linux `server-panel-v4-agent` command and systemd installer. Registration reads the one-time token through stdin and persists only the Panel-issued credential in `/etc/server-panel-v4-agent/config.json` with mode `0600`; its parent directory is restricted to the dedicated V4 service account.
- Agent HTTPS uses normal CA verification by default, with an optional CA file or SHA-256 SPKI pin. Insecure TLS bypass is not implemented.
- Added Linux CPU, memory, swap, disk, disk I/O, network, load, uptime, process count and process-top collection. The payload is normalized by the existing `MonitoringSample` path; Agent monitoring uses the existing Current and History endpoints and never falls back to Direct SSH.

## Operations

Build the Linux binary with `GOOS=linux GOARCH=amd64 go build -o server-panel-v4-agent ./cmd/agent`. An administrator creates a registration token from the protected host endpoint, then runs `PANEL_URL=... HOST_ID=... AGENT_ID=... ./deploy/agent/install-linux.sh ./server-panel-v4-agent` on the target. The installer prompts for the one-time token without echoing it and enables `server-panel-v4-agent.service`; this distinct name prevents conflicts with any V3 Agent service.

Status and logs use `systemctl status server-panel-v4-agent` and `journalctl -u server-panel-v4-agent -f`. Restart uses `systemctl restart server-panel-v4-agent`. Uninstall is deliberately a manual, confirmed operation and is not automated by this repository.

## Validation Boundaries

- Unit and package tests cover token hashing, TTL, replay, host binding, invalid credential, offline/reconnect, Agent sample routing, and HTTPS configuration validation.
- At the time this implementation record was written, no VMware installation had been performed. The later Phase 3A.1 acceptance document records the completed real-host result.
