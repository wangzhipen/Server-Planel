# Installation (v4.0.0)

Supported: Linux (systemd) for the panel and Linux agent; Windows for the
Windows agent. The panel itself runs on Linux in production.

## Build

```sh
CGO_ENABLED=0 go build -o server-panel-v4       ./cmd/panel
CGO_ENABLED=0 go build -o server-panel-v4-agent ./cmd/agent
CGO_ENABLED=0 go build -o server-panelctl       ./cmd/panelctl
```

## Panel (Linux)

```sh
sudo RELEASE=v4.0.0 ./deploy/install.sh
```

What it does:
- Creates system users `server-panel` and `server-panel-v4-agent`.
- Creates `/opt/server-panel/{current,releases,backup,config}`,
  `/var/lib/server-panel/data`, `/var/log/server-panel`.
- Installs the release to `/opt/server-panel/releases/v4.0.0` and points
  `current` at it.
- Generates `/etc/server-panel.env` once (mode 600) with a fresh
  `PANEL_CREDENTIAL_ENCRYPTION_KEY`; it never overwrites it on upgrade.
- Installs and enables `server-panel.service`.

Verify:

```sh
systemctl status server-panel
curl -fsS http://127.0.0.1:3000/health   # {"status":"ok","version":"v4.0.0",...}
```

Create the first admin (reads/writes the same SQLite DB as the panel):

```sh
sudo ./server-panelctl --db /var/lib/server-panel/data/v4-panel.db \
  admin create --username admin
```

## Reverse proxy (TLS)

The Go listener is HTTP/WS only. Terminate TLS with the sample
`deploy/nginx/server-panel.conf` and set `PANEL_V4_TRUSTED_PROXY_CIDRS` to the
proxy addresses so Secure cookies and WSS URLs are derived correctly.

## Linux agent

```sh
sudo PANEL_URL=https://panel.example.com ./deploy/agent/install-linux.sh
```

The script enrolls with a one-time token read from stdin and installs the
dedicated `server-panel-agent-v8.service` under `server-panel-v8-agent`.
The root-owned structured software helper uses a Unix socket; the Agent keeps
`NoNewPrivileges=true` and receives no Docker group or sudo access.
Existing Python/V4 units are preserved. To migrate a dedicated V8 sidecar,
set `IMPORT_CONFIG` to its enrolled configuration and `REPLACE_SERVICE` to its
`server-panel-agent-v8-*.service` unit. Enrollment, Relay/TLS policy and Host
identity are preserved. Re-running the installer upgrades and restarts only
the owned V8 units and retains a root-restricted installation backup.

To rotate an existing host's Agent credential after an administrator issues a
host-scoped enrollment token, stop that Agent service and pass the token to the
existing Agent binary over standard input:

```sh
sudo systemctl stop server-panel-agent-v8.service
sudo /usr/local/libexec/server-panel-v8/server-panel-agent re-enroll \
  --config /etc/server-panel-agent-v8/config.json --token-stdin
sudo systemctl start server-panel-agent-v8.service
```

The command requires an existing registered config, preserves its Host ID,
Agent ID, Relay/TLS/proxy settings and allowed file roots, and stores only the
new server-issued credentials. The token is never accepted as a command-line
argument or written to the Agent config. If the service cannot be stopped,
leave it stopped and resolve the service issue before re-enrollment.

## Windows agent

Run an elevated PowerShell and use
`deploy/agent/install-windows.ps1` (service install) or
`deploy/agent/install-service-elevated.ps1`. The Windows agent registers the
same way and stores its config under `C:\ProgramData\ServerPanel\Agent`.

## Configuration reference

See `docs/admin-guide.md` for the full environment variable reference.
