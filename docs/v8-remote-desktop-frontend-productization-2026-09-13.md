# V8 Remote Desktop Frontend Productization

Date: 2026-09-13
Branch: `feature/v8-secure-remote-connectivity`
Candidate baseline: `0f06cc0`
Production: unchanged (`v8.9.9-vnc-r18`)

## Scope and architecture

This round productizes the existing V8 Agent/Relay/VNC path as a compact remote desktop workspace. The request chain is now:

`React RemoteDesktopPage → generated V8 client → desktop.status/create gateway route → DesktopHandler → RemoteDesktopService → RemoteDesktop → Agent/Relay tunnel → SSH/Agent target → browser feedback`

The page remains a global route (`/app/remote-desktop`) with the selected host in `hostId`; selecting a host no longer rewrites the page to `/hosts/:id/overview`. The existing noVNC, streaming, stop, disconnect, credential, copy and diagnostics paths remain available.

## Implemented changes

- Added the V8 `desktop.status` contract and generated clients. The response is the only UI readiness source and includes host, Agent/Relay liveness, protocol capabilities, target, state, reason code, timestamp and revision.
- Added `DesktopTarget` with `local` and `lan` modes. Local resolves server-side to loopback and the protocol default; LAN requires a private, non-loopback address and the fixed desktop ports (VNC 5900/5901 or RDP 3389). DNS is resolved once before the short-lived session is stored.
- Enforced target validation in both status and create paths. Invalid targets return `TARGET_INVALID`/HTTP 400 even when the Agent is offline; a valid target cannot create a session while Agent or Relay is unavailable.
- Added explicit reason codes for Agent/Relay offline, target policy, no GUI, RDP unsupported and VNC installation/service/listener failures. The UI displays the backend reason and keeps the connect action disabled until `desktopReady=true`.
- Added target mode to Agent/Relay desktop-open frames. LAN mode is permitted only through the bounded desktop policy; arbitrary browser TCP proxying is not introduced. Desktop provisioning is now admin-only in both the V8 contract and handler guard; members retain host-scoped status/connect access.
- Replaced the oversized page with a compact host/target/protocol/status workspace. Connection settings are collapsed, the display is shown only after a session exists, and AbortController plus generation checks prevent stale responses and release stopped sessions.
- Regenerated contracts, hashes and frontend manifests. The asset staging build now leaves only referenced current assets.

## Security and consistency controls

Host authorization is checked in the service and handler boundary. Target policy rejects loopback, public and metadata destinations, and restricts the protocol port. LAN sessions store the resolved server-side target rather than trusting a browser socket address. Credentials remain request-scoped and are not copied into the session map or status response. Route policy covers `desktop.status` as a host-scoped V8 operation.

## Validation evidence

| Gate or path | Result | Evidence |
| --- | --- | --- |
| Targeted Go packages | PASS | `go test ./internal/remote ./internal/api ./internal/agentclient ./internal/agenttunnel ./internal/agentsession` |
| Full Go tests | PASS | `go test ./... -count=1` |
| Go race tests | PASS | `CGO_ENABLED=1 go test -race ./... -count=1 -p 1` |
| Go vet/build | PASS | `go vet ./...`; `go build ./...` |
| Frontend | PASS | `npm run typecheck`; `npm test -- --run` (23 files, 69 tests); `npm run build` |
| Panel assets | PASS | `npm run build:panel`; `npm run assets:check` (no missing or unreferenced assets) |
| Contract/V8-only | PASS | route contract hash `6314c2993bb2c55dc61f738b9a17cf94c59fd2ebf80632ce0cd8f89b01efbf8a`; V8 YAML hash `dcdc95938e05c4213d511c5ff45bc79a798dfbf179a25450f2d3160e4f1d76c9`; `go run ./cmd/contractgate`; `go run ./cmd/v8onlygate` |
| Connectivity security | PASS | `scripts/tunnel-security-gate.ps1`; `scripts/sensitive-scan.ps1`; `git diff --check` |
| Candidate health | PASS | local candidate panel on `127.0.0.1:18088`: `/health=200`, `/ready=200` |
| Real browser route | PASS | Chromium CDP login and `/app/remote-desktop?hostId=...`; page stayed on the remote desktop route after host reconciliation |
| Real browser status | PASS | local target returned `AGENT_OFFLINE`; LAN private target returned `AGENT_OFFLINE`; loopback/public/invalid-port LAN targets returned `TARGET_INVALID` |
| Real browser create failures | PASS | invalid LAN create returned HTTP 400; valid LAN create without a live Agent returned HTTP 503 |

## Full business acceptance limits

The candidate panel intentionally used an isolated SQLite database with no live Agent or Relay and did not alter production. Therefore a normal `desktopReady` VNC session, a live LAN connection, Windows capability smoke, Linux headless smoke, RFB canvas input, and production rollout were not executed in this round. They require a disposable connected Agent/Relay fixture or explicit production approval. These are environment/test-scope limits, not code failures; the offline and invalid-target paths were executed against the candidate.

No new P0/P1 issue was found by the gates. Remaining operational risk is the availability of a real connected Agent/Relay fixture for the positive path; the protocol and private-target policy are bounded on the server and Agent sides.

## Compatibility and delivery

Only additive V8 contract/client fields and the global desktop route behavior changed. Existing V8 desktop session and WebSocket routes remain in place. Generated clients, manifests and hashes were regenerated. Production was not changed, merged, tagged or deployed in this round. Delivery commit and push status are reported with the final response.
