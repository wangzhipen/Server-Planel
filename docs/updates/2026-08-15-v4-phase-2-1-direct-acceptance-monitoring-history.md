# V4 Phase 2.1 Direct Acceptance, Monitoring History, and SelectedHost

## Delivered

- Completed real Direct SSH acceptance against the configured VMware Linux test host using only process-scoped test environment variables.
- Added strict negative-path integration coverage for invalid host keys, invalid SSH authentication, handshake timeout, context cancellation, and Agent-mode Direct fallback refusal.
- Expanded the WSS WebShell acceptance path to cover UTF-8 output, Ctrl+C, terminal resize, concurrent sessions, browser-disconnect cleanup, reconnect, and Ping/Pong keepalive. The production heartbeat remains 25 seconds; tests use a temporary shorter interval only to validate the live protocol path.
- Added `MonitoringService` as the single normalized `MonitoringSample` path for Current and History.
- Added SQLite monitoring history with 1h, 6h, 24h, and 7d ranges, server-side time buckets, and average/minimum/maximum metrics for CPU, memory, disk usage, disk I/O, network, load, and process count. Process Top is intentionally excluded from stored history; samples older than seven days are removed during writes, and same-second refreshes update rather than fail.
- Added protected Current and History HTTP endpoints and an SSR monitoring real/history view. Thin browser JavaScript refreshes Current every 10 seconds and draws CPU, memory, disk/I/O, and network RX/TX trends from server-owned API data.
- Added server-side SelectedHost precedence: authorized URL host, session host, then first accessible host. Invalid or unauthorized stored selection is cleared and rendered with an actionable notice. WSS WebShell now requires that same session-selected Host and rejects conflicting query values.

## Validation

- Real VMware Direct SSH: pass.
- Real VMware WSS WebShell: pass.
- Real VMware Current Monitoring and HTTP Current/History API: pass.
- Automated Go test, vet, build, JavaScript syntax, and diff checks: run before release.
- Race detector: blocked in this Windows session because `CGO_ENABLED=1` cannot locate a usable `gcc` executable on `PATH`. No toolchain changes were made.

## Scope

Phase 2 is closed. Agent, Files/Transfer, Software, AI, and production cutover remain out of scope for this worktree phase.
