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


## REAL POSITIVE PATH ACCEPTANCE

Acceptance date: 2026-09-13. The isolated candidate was rebuilt from source HEAD `77de2ab14c49b67400e93233c16df4bb53ff0e9e` with release identity `v8.9.9-vnc-r18`; the candidate Panel listened only on `127.0.0.1:18088` and used `data/v8-acceptance.db`. Production `111.230.247.203` was not contacted or changed.

### Defect closed before acceptance

`V8-FE-001` was reproduced with the candidate browser: `window.SERVER_PANEL_V8_API.getDesktopStatus` was undefined even though the generated function existed, so the remote desktop page could not issue its status request. The root cause was the missing export in `cmd/contractgen/main.go`. The export was added, all generated clients/static API files were regenerated, the React bundle and Panel assets were rebuilt, and the browser regression below observed a real `/api/v8/hosts/<id>/desktop/status` request and `DESKTOP_READY` feedback.

### Candidate and browser evidence

| Path | Result | Evidence |
| --- | --- | --- |
| `/health` and `/ready` | PASS (real) | Both HTTP 200. Every ready check was true, including `remote_desktop`, `agent`, `agent_protocol`, `frontend_manifest`, `frontend_version`, `contract_hash`, `schema_compatible`, `monitoring`, `transfer`, `backup` and `ai`. Runtime reported `v8.9.9-vnc-r18`, commit `77de2ab14c49b67400e93233c16df4bb53ff0e9e`, schema 14 and Agent protocol v8. |
| Windows Agent status sync | PASS (real) | Isolated Agent PID was stopped; after the heartbeat TTL the status endpoint returned `agentOnline=false`, `desktopReady=false`, `relayOnline=false`, `reasonCode=AGENT_OFFLINE`. The same Agent binary/config was restarted and status returned `DESKTOP_READY` with both Agent and Relay online. The installed Windows service was left untouched. |
| Windows capability sync | PASS (real) | V8 capabilities returned HTTP 200; Windows Home correctly reported RDP unsupported and TightVNC installed/running/listening on port 5900. |
| Local VNC API/RFB | PASS (real) | `POST /api/v8/hosts/<agent-host>/desktop/sessions` returned 201 with protocol/provider `vnc`; browser WebSocket received `RFB 003.008`, VNC security type 2, auth status 0, ServerInit 1920×1080 and a non-empty framebuffer. |
| Credential boundary | PASS (real) | A wrong VNC password received a non-zero RFB auth status while Agent/Relay status stayed ready. The correct password then completed the RFB path. No password was written to the report or API response. |
| Chromium positive path | PASS (real) | Headless Chromium CDP used the candidate route `/app/remote-desktop?hostId=...`; the compact page stayed on that route, `getDesktopStatus` was a function, status showed ready, canvas readback was 1920×1080 with non-zero pixels, real mouse and F15 keyboard events were dispatched, disconnect removed the active control, and the session cleaned up. Screenshot: `data/desktop-candidate-positive-final.png`. |
| Host switch | PASS (real) | Chromium switched from the Agent host to the direct `192.168.64.125` host and observed the direct host offline status, then switched back and observed the Agent host ready status. Resource entries showed status requests for both host IDs, with no stale host session retained. |
| Member authorization | PASS (real) | A disposable member created through the V8 API could log in, but `POST /api/v8/hosts/<agent-host>/desktop/sessions` returned HTTP 403. The disposable user was removed from the candidate database. |
| Session cleanup | PASS (real) | Browser disconnect completed, the active disconnect control disappeared, and subsequent API/RFB cleanup left no active desktop session. |
| LAN VNC positive path | NOT EXECUTED | The authorized RFC1918 host `192.168.64.125` was checked read-only over SSH; it had no VNC process/listener (`5900` closed) and is therefore not a valid positive VNC fixture. No production or existing service was altered and no fake VNC server was introduced. |
| Linux NO_GUI positive/negative path | NOT EXECUTED | No disposable Linux Agent connected to the isolated candidate Panel was available. The existing LAN host and its services were inspected read-only only; its production-connected Agent was not repointed. |
| Standalone external Relay smoke | NOT EXECUTED | The isolated Windows machine's TCP 443 is occupied by VMware Hostd. The candidate Agent transport reported `relayOnline=true` and the end-to-end desktop path passed; replacing the host service to force a standalone Relay would violate isolation. |

### Observable counters and limits

No candidate `/metrics` endpoint was exposed on the isolated Panel (the `/metrics` path serves the authenticated SPA), so counters were recorded from real API, WebSocket and browser state rather than invented metrics. After the generated-client fix: `FRONTEND_READY_BACKEND_FAIL=0`, `BACKEND_READY_FRONTEND_NOT_READY=0`, active browser WebSockets after disconnect `0`, desktop sessions after cleanup `0`, queue `0`.

### Verification gates

- FAST: affected Go packages passed; `npm run typecheck` passed; 23 frontend test files and 69 tests passed.
- INTEGRATION/FULL: `go test ./... -count=1`, `CGO_ENABLED=1 go test -race ./... -count=1 -p 1`, `go vet ./...`, `go build ./...`, `npm run build`, `npm run build:panel`, `npm run assets:check`, `go run ./cmd/contractgate`, `go run ./cmd/v8onlygate`, tunnel security gate, sensitive scan and `git diff --check` all passed.
- Remaining unexecuted items are the missing real LAN VNC fixture, isolated Linux NO_GUI Agent and standalone external Relay process. They are recorded as not executed, not as code or production blockers.

Final acceptance state for the requested frontend positive path: READY_FOR_FRONTEND_VISUAL_REVIEW. Production remains unchanged.

## FRONTEND VISUAL POLISH ONLY

Acceptance date: 2026-09-13. This pass changes presentation and browser-only affordances; the V8 API, WebSocket, Agent, Relay, session, credential and permission semantics are unchanged.

### UI changes

- `frontend/src/pages/remote-desktop-page.tsx` now presents one compact workspace with a subdued RDP/VNC subtitle, 42/28/30 host/mode/protocol proportions, LOCAL/LAN segmented control, a small state dot, one-line transport metadata, folded credentials/quality settings, expandable diagnostics, and a session header with fullscreen/disconnect controls.
- `frontend/src/components/runtime-contract-banner.tsx` is a compact expandable status strip; hashes remain available in the expanded detail instead of consuming the page above every workspace.
- `frontend/src/layouts/main-layout.tsx` keeps the global AI launcher as a draggable 48px circle, resets stale positions under a new storage key, and avoids marked controls, diagnostics, the runtime strip and the active desktop surface using live DOM geometry.
- Chinese labels remain the primary copy; English keys were added for the new status, credential, diagnostics and fullscreen labels.

### Real Chromium visual matrix

| State | Result | Screenshot | Browser evidence |
| --- | --- | --- | --- |
| READY idle, 1920×1080 | PASS (real) | `data/remote-desktop-visual-ready-1920.png` | ready dot, compact banner, collapsed settings and AI launcher visible; no horizontal overflow |
| LOCAL settings, 1440×900 | PASS (real) | `data/remote-desktop-visual-local-1440.png` | credential row and quality selector expanded; current-host mode hides LAN address/port |
| LAN settings, 1280×720 | PASS (real) | `data/remote-desktop-visual-lan-1280.png` | segmented LAN selected; `192.168.64.125` and port `5900` fields rendered; no horizontal overflow |
| CONNECTED Canvas, 1440×900 | PASS (real) | `data/remote-desktop-visual-connected-1440.png` | real VNC canvas `1920×1080`, non-zero readback, keyboard path, session header, diagnostics and disconnect cleanup |
| OFFLINE/error, 1280×720 | PASS (real) | `data/remote-desktop-visual-offline-1280.png` | direct host showed `Agent 当前离线`; connect action was disabled and status used the gray offline tone |

AI launcher geometry was measured in each state after DOM updates. All five screenshots had `noHorizontalOverflow=true` and `aiBlockerIntersect=false`; the mutation observer repositions the circle when settings, LAN fields, diagnostics or the canvas appear. The 1920, 1440 and 1280 viewport checks were executed against the real Chromium CDP page, not a mocked DOM.

### Functional regression after visual changes

The candidate Panel was rebuilt from the same V8 source and served on `127.0.0.1:18088` with the isolated acceptance database. Real Chromium verified the READY status request, enabled Connect, LOCAL/LAN switching, LAN address/port entry, request-scoped password input, VNC session creation, 1920×1080 framebuffer readback, keyboard dispatch, diagnostics expansion, disconnect and zero residual canvas. Switching to the direct host produced the expected offline status and disabled Connect. Production `111.230.247.203` was not contacted.

### Gates

- **FAST / frontend:** `npm run typecheck` PASS; `npm test -- --run` PASS (23 files, 69 tests).
- **Build / assets:** `npm run build` PASS; `npm run build:panel` PASS; `npm run assets:check` PASS (no missing or unreferenced current assets); manifests regenerated from the current asset tree and V8 contract hash remained unchanged.
- **Repository hygiene:** `git diff --check` PASS. No Go source, API contract, WebSocket contract, Agent binary, Relay configuration or production data was changed in this pass.

Final visual state: READY_FOR_VISUAL_REVIEW. Production remains unchanged.
## FINAL UI INFORMATION ARCHITECTURE POLISH

Acceptance date: 2026-09-13. This final pass is frontend-only. It does not change the V8 API contract, Gateway, Handler, Service, Repository, Agent, Relay, desktop session or permission semantics. The isolated candidate Panel remained on 127.0.0.1:18088; production 111.230.247.203 was not contacted.

### Delivered information architecture

- The primary navigation now reads 总览 → 主机 → 远程连接 → 应用中心 → 监控 → 任务 → AI 与扩展 → 设置. The navigation label is 远程连接; the global Header title is 远程桌面 with 安全连接 Windows / Linux 设备.
- The remote desktop page no longer renders an inner host selector. The Header host selector is the only host context control. Changing it keeps /app/remote-desktop in place and refetches status under the existing V8 query cancellation and request-generation guard.
- Normal runtime alignment is silent. A compact expandable 系统组件版本不一致 / 查看详情 disclosure is shown only when the runtime endpoint fails or hashes mismatch; version, runtime and hashes remain in the details.
- The sidebar brand is 服务器管理面板 / 轻量运维平台; the engineering/runtime copy and the bottom-left AI status card were removed.
- READY is one status row (● 已就绪, VNC · 安全连接). Connected mode uses a compact host/session header with wait time, first frame, canvas size, fullscreen, disconnect, settings and a compact diagnostics disclosure. The noVNC canvas is immediately below and expands to the available width.
- Unconnected mode uses the LOCAL / LAN segmented control. LOCAL has no address/port fields; LAN exposes address/port and a user-facing 地址有效 state. Protocol reads 自动, with a subdued 当前推荐：VNC; unavailable RDP remains neutral and disabled. Credentials and quality stay under collapsed 连接设置, with 用户名 [可选], 域 [可选], 密码 [仅本次连接] and 凭据仅用于本次连接，不会保存明文.
- Offline mode reads ● 主机离线, Agent 未连接, 暂时无法建立远程桌面连接; the connect action is disabled. Provider/reason codes are mapped to user-facing messages and are not rendered in the primary page.
- The global AI entry remains a draggable 48px circle. Its position is persisted, revalidated after layout changes and moved away from marked CTAs, diagnostics and the desktop canvas. Clicking it opens the assistant over the current route without navigating to /ai.

### Real Chromium matrix

| State | Result | Evidence |
| --- | --- | --- |
| READY, 1920×1080 | PASS (real) | data/remote-desktop-final-ui-ready-1920.png; Header title/description, single global host selector, active 远程连接, silent runtime banner, LOCAL/LAN, and 已就绪 were observed. scrollWidth=1920, AI/blocker intersection false. |
| LOCAL settings, 1440×900 | PASS (real) | data/remote-desktop-final-ui-local-1440.png; credential and quality fields visible, no LAN fields; scrollWidth=1440, AI/blocker intersection false. |
| LAN, 1280×800 | PASS (real) | data/remote-desktop-final-ui-lan-1280.png; 192.168.64.125:5900, 地址有效, RDP · 当前不可用; scrollWidth=1280, AI/blocker intersection false. |
| CONNECTED, 1440×900 | PASS (real) | data/remote-desktop-final-ui-connected-1440.png; real VNC session, canvas 1920×1080, non-zero readback, first frame 0.3s, compact header and no duplicate connect button. scrollWidth=1425. |
| Diagnostics expanded, 1440×900 | PASS (real) | data/remote-desktop-final-ui-diagnostics-1440.png; host connection, secure channel, VNC service, protocol, credential scope and last checked time were visible. |
| OFFLINE, 1280×800 | PASS (real) | data/remote-desktop-final-ui-offline-1280.png; 主机离线, Agent 未连接, disabled connect, no horizontal overflow (scrollWidth=1280). |

### Functional regression

| Check | Result | Evidence |
| --- | --- | --- |
| Global host context | PASS (real) | Chromium changed the Header host from the connected host to the direct offline host and back. URL stayed /app/remote-desktop?hostId=...; the page observed offline then READY status with only the global host selector. |
| AI global entry | PASS (real) | Clicking the floating button opened the assistant while preserving the remote desktop URL; the assistant was visible without route navigation. |
| READY/LOCAL/LAN/AUTO | PASS (real) | Real V8 status requests and DOM state showed READY, LOCAL hiding target fields, LAN address/port, AUTO and recommended VNC. |
| Session/connect/stop | PASS (real) | Existing V8 Agent/Relay/VNC fixture produced a real noVNC canvas and first frame; disconnect removed the canvas and the active session UI. |
| RDP unavailable | PASS (real) | The protocol selector rendered RDP · 当前不可用 as disabled for the connected host in LOCAL and LAN views. |
| Offline/error feedback | PASS (real) | Direct host returned backend AGENT_OFFLINE; UI rendered mapped offline copy and disabled the connect action. |

### Gates and limits

- Executed: npm run typecheck; npm test -- --run (23 files, 69 tests); npm run build; npm run build:panel; npm run assets:check (no missing/unreferenced assets); git diff --check; serialized Chromium CDP matrix above.
- Static/source: only frontend route metadata, i18n, layout/sidebar/runtime banner and remote desktop page/assets changed. No Go/API/contract/Agent/Relay/production files changed.
- Not executed: Go/contract gates were not rerun because this pass changed no Go source or contract. Full production smoke and deployment were intentionally not performed.
- Production: unchanged. No production remote access or configuration was used.
- P0/P1: 0 / 0 for this frontend pass. The isolated browser checks did not reveal a remaining UI or lifecycle defect.

Final state: READY_FOR_PRD_REVIEW. The frontend information architecture and remote desktop presentation are ready for product review.
