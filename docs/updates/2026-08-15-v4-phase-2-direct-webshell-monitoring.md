# V4 Phase 2 Direct SSH, WebShell, and Monitoring

## Delivered

- Added a server-owned Direct SSH client with password/private-key authentication, connect and handshake timeouts, context cancellation, command output limits, and connection cleanup.
- Enforced SSH host-key verification through `PANEL_V4_KNOWN_HOSTS` or `PANEL_V4_SSH_HOST_KEY_FINGERPRINTS`. An absent allowlist leaves Direct WebShell and Direct Monitoring unavailable.
- Added authenticated WSS WebShell transport: session authentication, Host access resolution, Direct-only routing, SSH PTY, resize, UTF-8 input/output, server-initiated 25-second ping/pong keepalive, and disconnect cleanup.
- Made SSH handshake cancellation deterministic: the cancellation watcher is joined before a successful connection is returned, so a concurrent request cancellation cannot later close that returned connection.
- Added one normalized Linux Direct `MonitoringSample`, including per-interface RX/TX rates derived from consecutive samples, the protected `GET /api/v4/hosts/:hostId/monitor/current` endpoint, and server-rendered monitoring summary, network, and process-top sections.
- Added integration tests gated behind the `integration` build tag. They require environment variables and never include credentials in source, output, or logs.

## Real Validation

- V4 Go Direct SSH connected to the designated Linux VMware host using strict host-key verification.
- V4 Go ran only the required read-only SSH commands: `hostname`, `whoami`, `uname -a`, and `uptime`.
- V4 Direct Monitoring collected and normalized a live Linux sample.
- V4 WSS WebShell created a real SSH PTY and completed an input/output round trip.

## Static Validation

- `go test ./...`
- `go vet ./...`
- `go build -o .\\build\\panel.exe .\\cmd\\panel`
- `git diff --check`

## Deferred

- Monitoring history and Agent/Windows collectors.
- Agent, Files, Transfer, Software, AI, RDP/VNC, and production cutover.
