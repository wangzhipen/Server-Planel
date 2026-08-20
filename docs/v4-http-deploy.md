# V4.0.0 HTTP Production Deployment

Deploys the Go Server Panel V4 in HTTP-only mode (no HTTPS/TLS) to production.

## Target

- Server: 111.230.247.203 (Linux, 2 CPU, 1.9G RAM, 40G disk)
- Access: http://111.230.247.203:8080
- Listen: 0.0.0.0:8080 (HTTP only; no 443/TLS/certificate/CA/SPKI)

## Layout

```
/opt/server-panel/
├── current -> releases/v4.0.0   (atomic symlink)
├── releases/                    (one dir per release)
├── backup/                      (per-deploy snapshots: env, db, prev release)
└── config/
```

## Files

- `deploy/http/deploy-http.sh` — on-server deploy: backup, stage release, write
  `/etc/server-panel.env` (chmod 600, key generated on server), install systemd
  unit, atomic switch, enable+start, health check with auto-rollback, open
  TCP 8080 only.
- `deploy/http/server-panel.env.template` — config template (no secrets).
- `deploy/systemd/server-panel-http.service` — systemd unit (boot start,
  auto-restart, journal logging, hardened).

## Run

```sh
# build static linux binaries + bundle (local)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o server-panel-v4 ./cmd/panel
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o server-panel-v4-agent ./cmd/agent
tar -czf v42-release.tar.gz server-panel-v4 server-panel-v4-agent web css

# on the server (as root)
RELEASE=v4.0.0 ./deploy-http.sh
```

## Data safety

- Existing SQLite DB is never overwritten; it is backed up before start.
- `/etc/server-panel.env` is backed up before replacement; mode 600.
- Rollback restores previous release symlink + env and restarts.

## Agents

Linux/Windows agents point to `http://<server-ip>:8080` (WS allowed, WSS not
used). Enrollment via `server-panelctl agent enrollment create` +
`server-panel-v4-agent register --token-stdin`; heartbeat confirmed over HTTP.

## Verification

- `curl http://127.0.0.1:8080/health` and `/ready` → `version v4.0.0`, ok/ready.
- Unauthenticated `/servers` → 302 `/login` over HTTP (no HTTPS redirect).
- admin login / create member (201) / member 403 on `/api/v4/users`.
