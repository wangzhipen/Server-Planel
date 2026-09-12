# Server Panel V8 V1.0 Product Finalization

Date: 2026-09-13
Branch: `feature/v8-secure-remote-connectivity`
Baseline reviewed: `50b475cffc6a77756c1799b79948916551a93d5b`
Production: `111.230.247.203` (`v8.9.9-vnc-r18`) — unchanged

## 1. Product Scope

The V1.0 scope is frozen to a lightweight personal and small-team operations panel: host and credential management, terminal, files, system operations, Docker/Compose, websites/Nginx, databases, backups, remote desktop, monitoring, tasks, application templates, AI assistance, plugins/MCP, users and settings. No CMDB, workflow builder, Kubernetes, enterprise policy or multi-tenant expansion was added.

## 2. IA

Primary navigation is `总览 → 主机 → 远程连接 → 应用中心 → 监控 → 任务 → AI 与扩展 → 设置`. Host workspace routes retain host context under `/app/hosts/:hostId/*`; system functions remain workspace submodules. The floating AI launcher opens in place and does not navigate to `/app/ai`.

## 3. UI Consistency

| Area | Header/CTA | Loading/empty/error/offline/permission | Dangerous action | Responsive result |
|---|---|---|---|---|
| Dashboard | Compact summary, hosts CTA | Metrics and backup states derive from V8 responses | N/A | PASS |
| Hosts/credentials | Host list and add/edit actions | Query errors and empty host guidance | Delete confirmation and busy lock | PASS |
| Host workspace | Single host selector in header | Capability and Agent offline states | Service/process/file/software confirmations | PASS |
| Terminal/files/transfers | Direct action toolbar | Connection, upload/download and task feedback | Delete/overwrite confirmations | PASS |
| System/Docker/Compose | Resource-specific primary action | Backend capability and empty states | Stop/restart/delete confirmation | PASS |
| Website/database/backup | Section toolbar | Structured backend errors and task status | Restore/delete confirmation | PASS |
| Remote connection | Local/LAN, compact session header | Backend reason codes, connecting and disconnecting | Credential/session boundaries | PASS (real Chromium prior matrix) |
| Monitoring/tasks | Host/time-range and task controls | Offline, loading and task lifecycle states | Cancel/retry/rollback controls | PASS |
| Apps/AI/plugins/MCP | Template/provider/tool controls | Provider/tool errors and waiting states | Execution confirmation at service layer | PASS |
| Users/settings | Admin controls and section tabs | Permission and validation feedback | User/credential changes confirmed | PASS |

The dashboard hero was reduced to a compact bordered summary, duplicate AI CTA was removed, engineering labels were localized, and the document title is now user-facing Chinese. Host CRUD now disables duplicate submissions and shows a spinner while saving or deleting.

## 4. Backend Truth

All business requests use the generated V8 client and `/api/v8/*` or `/ws/v8/*` contracts. Handlers enforce authentication, host access and feature capability before services execute. The UI consumes response state/reason fields; it does not infer remote readiness from a button or cached object.

| Module | Backend truth source | Ready/reason | Frontend derivation | Result |
|---|---|---|---|---|
| Dashboard | `dashboard`, `hosts`, `backup` V8 queries | response success and counters | metric cards | PASS |
| Hosts/credentials | host and credential services | host status / validation errors | list and forms | PASS |
| Terminal/files/transfers | Agent/SSH access and task center | connection/task status | terminal/upload/task UI | PASS |
| System | service/process/port/network/cron/software handlers | capability + operation result | status badges and actions | PASS |
| Docker/Compose | Docker capability and operation result | `dockerReady`/operation error | resource list and tasks | PASS |
| Website/database | website/database service responses | capability/reason and result | lists/forms | PASS |
| Backup/restore | preflight, artifact verification and restore job | `backupReady`, job state/reason | plan/task panel | PASS |
| Remote connection | `desktop.status` and session result | `desktopReady`, reason code | connect disabled until ready | PASS |
| Monitoring | monitor query/SSE snapshots | host online and sample availability | charts/empty/offline | PASS |
| Tasks | shared Task Center | Pending/Running/Success/Failed/Canceled | status and logs | PASS |
| App Center | catalog/preflight/install task | preflight and task state | installation task link | PASS |
| AI | provider registry, context and tool result | provider/tool errors and stream state | waiting/stream/error/retry | PASS |
| Users/permissions | auth, HostAccessResolver and feature policy | 401/403 and resource ownership | permission state | PASS |
| Settings/plugins/MCP | settings/plugin contracts | validation, policy and tool result | forms and diagnostics | PASS |

The audit found and closed two additional fake-progress paths. Application, backup and deployment views now render `等待后端进度` unless a finite backend value exists. A missing host in the disabled software query no longer returns `success: true`.

## 5. Host

Host list fields remain name, address, OS, connection mode, online state, resource summary, labels and last-seen data. CRUD actions use V8 services, are guarded against duplicate submission, and refresh the list after a confirmed result. Host access is rechecked server-side for every workspace operation.

## 6. Terminal

Terminal routes use the V8 connection manager and task/session lifecycle. Direct Agent, relay and SSH selection remains an internal policy. Browser disconnect does not cancel an accepted persistent task; explicit stop propagates cancellation.

## 7. Files

Browse, upload, download, create, edit, rename, move, delete, permissions and archive operations remain available. Upload progress is derived from transferred bytes. Destructive operations require confirmation and the direct-file service enforces allowed roots and host authorization.

## 8. System

Services, processes, ports, network, cron, software and system information remain host workspace functions. Read operations render offline/capability states. Restart, stop, kill, uninstall, network and firewall changes use confirmation and service-side validation.

## 9. Docker

Container, image, network, volume, logs and terminal operations use the Docker capability path. Start/stop/restart/delete results are checked before the UI refreshes.

## 10. Website

Website/Nginx routes retain domain, port, reverse proxy, static site, SSL and basic configuration flows. Backend validation and task results are the source of truth; no successful state is inferred from form submission.

## 11. Database

Database and user management remain basic operations with credential IDs resolved server-side. Database backup/restore is routed through the backup service and task center; secrets are not placed in URLs, browser storage or logs.

## 12. Backup

File, website, database and configuration artifacts retain preflight, checksum verification, storage checks, restore plans, conflict preview, task state, cancellation, retry and rollback semantics. Missing progress is now shown as unavailable rather than 0%.

## 13. Remote Connection

The existing V8 `desktop.status → create session → Agent/Relay tunnel → noVNC/RFB → close session` chain is unchanged. Local and bounded RFC1918 LAN targets remain server-validated. The noVNC import was changed to an explicit native ESM glob so Vite development no longer fails during dependency scanning on top-level await; production still builds for ES2022.

The prior real Chromium acceptance matrix verified READY, LOCAL, LAN validation, CONNECTED canvas, diagnostics, offline host, host switching, input dispatch and cleanup. A second isolated V1 pass verified the current panel route and global launcher; no production target was used.

## 14. Monitoring

CPU, memory, disk, load, network and online state retain 15m/1h/6h/1d/7d ranges and explicit offline/empty feedback. The page does not claim a live sample when the Agent is unavailable.

## 15. Tasks

Task Center remains the common lifecycle for software, backup, restore, deployment, transfer and Agent operations. Cancellation, retry and rollback controls are enabled only from backend flags. Progress is never fabricated when absent.

## 16. App Center

Catalog and application instance flows retain preflight, install, upgrade, uninstall and delete paths. Long operations enter Task Center; UI refresh follows the task result. The no-host software fallback now reports unsuccessful context rather than a fake successful empty list.

## 17. AI

The global 48px draggable launcher is available on every tested route and opens over the current page. The compact assistant preserves host/page context, provider/model selection, conversation, streaming, stop, copy and retry. Waiting feedback is rendered before the first provider event; tool execution remains behind V8 service authorization and confirmation.

## 18. Users/Permissions

Admin and Member roles remain. Host access and feature capability are enforced at gateway/handler/service boundaries for HTTP, WebSocket, downloads, background tasks, AI sessions and MCP tools. Frontend-hidden controls are not treated as authorization.

## 19. Settings

System, appearance, runtime, Agent and AI settings remain separate sections. Engineering details are available in diagnostics/about surfaces; normal pages use user-facing copy. Validation errors are surfaced without swallowing the underlying failure.

## 20. Error/Loading/Empty

The audit checked loading, empty, error, offline, permission-denied and disabled states across the shared query/page components and real browser routes. Long operations expose a task entry or explicit waiting state. Timeout, disconnect and provider errors preserve the user request and allow retry.

## 21. Security

Static and service review covered HostAccessResolver, resource ownership, CSRF/session checks, WebSocket authentication, target policy, direct-file roots, path traversal, command construction, credential encryption, URL/storage/log leakage, output limits and V8-only routing. `v8onlygate`, tunnel security and sensitive scan all passed. Legacy API paths remain rejected by the existing server policy; no legacy dependency was added.

## 22. Real Browser Matrix

Environment: isolated local Panel on `127.0.0.1:18089`, copied SQLite database, current `web/static` assets, Chromium CDP on port 9415. Production `111.230.247.203` was not contacted.

| Matrix | Result | Evidence |
|---|---|---|
| Login and dashboard | PASS (real) | Chromium login and `/app/` rendered dashboard data and the AI launcher. |
| Hosts and host selection | PASS (real) | `/app/hosts`, two hosts and host workspace context rendered. |
| Global monitor/tasks/AI/settings | PASS (real) | `/app/monitor`, `/app/tasks`, `/app/ai`, `/app/settings/general` rendered with launcher. |
| Host workspace overview, monitor, terminal, files, transfers, services, processes, ports, software, cron, network, Docker, Compose, websites, database, backups, apps, diagnostics and remote desktop | PASS (real) | 19 host routes exercised; the four initial CDP timing samples (processes/ports/database/backups) were individually repeated at a longer wait and passed. |
| Remote desktop positive/negative paths | PASS (real, prior candidate evidence) | READY, LAN validation, VNC canvas/RFB, diagnostics, disconnect cleanup and offline state are recorded in `docs/v8-remote-desktop-frontend-productization-2026-09-13.md`. |
| Destructive install/uninstall/delete/restore | NOT EXECUTED in this pass | No disposable connected Agent/remote target was available; service-side tests and prior isolated acceptance remain evidence. No production data was changed. |
| Browser permission-denied and provider-stream fault injection | NOT EXECUTED in this pass | Covered by Go/API tests and explicit error-state rendering; a dedicated browser fault fixture was not available. |

The route harness initially timed out while waiting for asynchronous data on four pages. This was a browser collection limitation, not a product failure; each affected route was then loaded independently with a longer wait and returned the correct route and launcher.

## 23. Gates

| Gate | Status | Execution evidence |
|---|---|---|
| FAST | PASS | affected Go checks, `npm run typecheck`, 24 frontend files/71 tests, contract and V8-only checks |
| INTEGRATION | PASS | `go test ./...`, `go vet ./...`, release builds, targeted race policy, frontend build/assets, contract, V8-only and tunnel security |
| FULL RELEASE | PASS | uncached Go tests, `CGO_ENABLED=1 go test -race -p 1 ./...`, vet/build, frontend build/tests, assets, contract, V8-only, tunnel security, sensitive scan |
| Manifest/contract | PASS | API contract `6314c2993bb2c55dc61f738b9a17cf94c59fd2ebf80632ce0cd8f89b01efbf8a`; frontend asset hash `cb7b39626ab3ce8583779a8a62de0a9fa83d975612a3b14fe820b370f9e72495`; feature hash `2f8c0c6eb713aae866821a59ce26e3b38307d96e9f15274595c2010d00ca9008`; schema 14; Agent protocol v8 |
| Release manifest gate | PASS | An isolated temporary release tree was built from current source/assets; `go run ./cmd/releasegate -root <isolated-release>` passed with binary hash `45a2323d2de4ed866d6ad9206f890ad25435282955873f65572aac7c65da65c4` |
| Production smoke/deploy | NOT EXECUTED | Explicitly excluded by the request; production unchanged |

The final full gate took approximately 486 seconds. The normal Go test, race test and build package tree were unchanged; no microservice or Go module-path rewrite was introduced.

## 24. P0/P1

| ID | Severity | Root cause | Fix/evidence | Status |
|---|---|---|---|---|
| V1-UI-001 | P1 | Running application instances displayed 100% when task progress was absent | `normalizeTaskProgress`; unavailable label and regression tests | CLOSED |
| V1-UI-002 | P1 | Host CRUD allowed duplicate submits and gave no delete busy feedback | `hostActionBusy`, disabled buttons, spinner and `finally` cleanup | CLOSED |
| V1-UI-003 | P1 | Dashboard used an oversized engineering hero and duplicate AI CTA | Compact product summary and hosts CTA | CLOSED |
| V1-UI-004 | P1 | Backup/deployment missing progress silently rendered 0% | backend-presence marker and unavailable label | CLOSED |
| V1-DEV-001 | P1 | Vite dev dependency scan rejected noVNC top-level await | native ESM glob and serve-time compatibility plugin | CLOSED; `npm run dev` starts |

Confirmed unhandled P0: 0. Confirmed unhandled P1: 0. The two browser fault fixtures listed as not executed are validation scope limits, not confirmed defects.

## 25. Release Readiness

Current source is ready for V1.0 production approval based on all automated gates, static architecture audit, isolated current-panel Chromium route coverage and prior real remote-desktop evidence. Production was not changed, deployed, merged or tagged. The release manifest after this source pass reports frontend hash `cb7b39626ab3ce8583779a8a62de0a9fa83d975612a3b14fe820b370f9e72495`; the candidate must be rebuilt and release-gated before any production rollout.

**Final state: READY_FOR_V1_PRODUCTION_APPROVAL**
