# Administrator Guide (v4.0.0)

## Environment variables (panel)

Set in `/etc/server-panel.env` (secrets) and the systemd unit (paths/bind).

| Variable | Purpose | Default / notes |
| --- | --- | --- |
| `PANEL_V4_BIND` | Listen address | `127.0.0.1:3000` (HTTP/WS only) |
| `PANEL_V4_DB_PATH` | SQLite path | `/var/lib/server-panel/data/v4-panel.db` |
| `PANEL_V4_STATIC_DIR` | Static assets | `.../web/static` |
| `PANEL_V4_LEGACY_UI_DIR` | Production CSS root | install dir |
| `PANEL_CREDENTIAL_ENCRYPTION_KEY` | base64 32-byte key for credential encryption | generated at install, mode 600 |
| `PANEL_V4_KNOWN_HOSTS` | known_hosts file for Direct SSH | or use fingerprints |
| `PANEL_V4_SSH_HOST_KEY_FINGERPRINTS` | pinned `host:port=SHA256:...` list | alternative to known_hosts |
| `PANEL_V4_PROMETHEUS_URL` | backend-only Prometheus endpoint | optional; never returned to the browser |
| `PANEL_V4_DIRECT_ALLOWED_ROOTS` | `host-id=/a|/b` server-owned Direct SFTP roots; optional `*=/path` is an explicit fallback for hosts without an exact entry, while exact entries always win | disabled until set |
| `PANEL_V4_TRUSTED_PROXY_CIDRS` | proxies allowed to set X-Forwarded-Proto/For | empty |
| `PANEL_V3_DB_PATH` | optional v3 DB to migrate once | empty |
| `PANEL_V4_WINDOWS_AGENT_URI` / `_SHA256` | publish Windows agent artifact with hash | optional |
| `PANEL_AI_PROVIDER_ID/NAME/BASE_URL/MODEL/API_KEY/REASONING` | AI provider; fail-closed when empty | optional |

No secret is ever placed in code, scripts, or the repository.

## Data directories

- Database: `/var/lib/server-panel/data/`
- Logs: journal (`journalctl -u server-panel`) and `/var/log/server-panel/`
- Config/secrets: `/etc/server-panel.env`, `/etc/server-panel/`
- Agent config (Linux): `/etc/server-panel-v4-agent/config.json`
- Agent config (Windows): `C:\ProgramData\ServerPanel\Agent\config.json`

## Agent config fields

`panelUrl`, `agentId`, `hostId`, `credential`, `agentVersion`, `allowedRoots`.
The one-time registration token is not stored.

## Services

- `server-panel.service` — boot start, `Restart=on-failure`, journal logging.
- `linux-agent.service` — boot start, `Restart=always`, journal logging.
- Windows agent — Windows service installed by the PS1 scripts.

## Operations

- Health: `curl /health`; readiness: `curl /ready`.
- First admin: `server-panelctl --db <db> admin create --username admin`.
- Rotate the encryption key by stopping the panel, re-encrypting credentials,
  and updating `/etc/server-panel.env` (plan a maintenance window).

## Backup

Copy `/var/lib/server-panel/data/v4-panel.db` and `/etc/server-panel.env`
(off-host). `upgrade.sh` already snapshots the DB per upgrade.
