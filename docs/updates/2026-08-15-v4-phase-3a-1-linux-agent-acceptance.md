# V4 Phase 3A.1 Linux Agent Integration Acceptance

## Test Environment

- The isolated V4 Panel ran on `https://192.168.64.1:8444` with a seven-day dedicated test CA and certificate SAN for the VMware-reachable LAN address. The V3 application and production deployment were not used.
- The Linux test host was the approved VMware host at `192.168.64.125`.
- The V4 Panel used an isolated `.data` SQLite database. Certificates, test database, test binaries, test credentials and test helpers remain ignored and are not committed.

## Real Acceptance

- VMware verified the Panel certificate against the test CA and received `/health` with `version: v4`.
- The Linux Agent installed as `server-panel-v4-agent.service`. Its distinct service, binary and configuration paths avoid collision with the existing V3 `server-panel-agent.service`.
- Registration, heartbeat, online status, OS/version, boot time, CPU, memory, disk, disk I/O, network addresses/RX/TX/packets/errors/drops, TCP connection count, load, uptime, process count and process-top reporting were verified through the protected Current API with `source: agent`.
- Current monitoring samples persisted through the existing MonitoringService and produced 1h, 6h, 24h and 7d History API responses.
- Stopping the V4 Agent for more than sixty seconds returned the final sample with `connectionStatus: offline`; starting and restarting the service restored `online` with the same Agent ID.
- Restarting the isolated V4 Panel preserved the Agent identity and history; the Agent recovered through its next heartbeat without re-registration.
- Actual negative checks rejected wrong host, wrong token, token replay, expired token, invalid Agent credential, and a TLS SPKI pin mismatch. The Agent transport performed CA validation or SPKI validation without a bypass.

## Compatibility Fixes

- Added explicit V4 TLS startup through `PANEL_V4_TLS_CERT_FILE` and `PANEL_V4_TLS_KEY_FILE`; the two settings must be configured together.
- Added `/health` for V4 deployment identification.
- Updated the Linux installer to accept `PANEL_CA_FILE`, persist the CA under its restricted configuration directory, and use a V4-specific systemd unit.
- Changed the unit hardening from systemd 219-incompatible `ProtectSystem=strict` and `ReadWritePaths` to supported `ProtectSystem=full` after real OpenCloudOS validation.
- Corrected Linux `/etc/os-release` parsing so the Agent accepts both `key=value` OS metadata and the colon-delimited kernel pseudo-files used for memory metrics.

## Validation

- `go test ./...`, `go vet ./...`, Go builds, `git diff --check`, and `CGO_ENABLED=1 go test -race ./...` passed on the development machine after installing a local WinLibs GCC toolchain under the ignored `.tools` directory.
