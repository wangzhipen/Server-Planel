# V8 Release Gate

Date: 2026-08-25

Base: `v7.5.0` / `41a16f5`

Candidate: `v8.0.0` / `4bd897c`

Branch: `feature/v8-architecture-upgrade`

Production: `http://111.230.247.203:8080`

## Gate result

The candidate was built, atomically deployed, browser-tested, rolled back to
the v7.5 release, and restored to the v8 candidate. The second enabled Linux
test Host was recovered and its real Agent/API path was revalidated. The gate
is ready for final repository closure; merge and tag operations remain pending
until the documented evidence is committed.

| Gate | Status | Evidence |
|---|---|---|
| Gin router and middleware | PASS | `go test ./internal/server ./internal/api/... ./internal/service/... ./internal/web/... ./internal/mcp/... ./internal/ai/...`; Auth, Permission, Audit, Request ID and Contract middleware paths exercised by the existing tests |
| V4/V7 compatibility | PASS (real production) | V4 Host/Docker/AI and V7 MCP Contract returned HTTP 200 after a fresh local Admin Recovery login against the restored candidate |
| V8 API | PASS (real production) | Test Host `/api/v8/hosts`, Host detail, host-scoped Docker, MCP Contract/Tools, Linux MCP invocations and AI Chat all returned HTTP 200 |
| Contract generation | PASS | `go run ./cmd/contractgen` and `go run ./cmd/manifestgen` |
| Contract Gate | PASS | `go run ./cmd/contractgate`; API Contract hash `91335273b89f4af0a113a484559f174dccf0605a39c63fff60ffca1ca96d9df0` |
| Runtime Contract | PASS (real production) | `/health`, `/ready` and `/api/v7/runtime` agree on commit `4bd897c`, version `v8.0.0`, API, frontend, MCP, API-version, schema, plugin and V8 hashes |
| Candidate artifact | PASS | `release-manifest.json` binary hash `90ee8ae47ed8f2fea4550bbae7a48781e23e4c7183544882a1edca7716bf0bb8`; frontend hash `c618956ce56aa3bca51e598cdd9f32e440e65b9f182fb93bb3a74d9d76d32570` |
| Production backup | PASS (real) | Database, `/etc/server-panel.env`, current release manifest and current pointer backed up under `/opt/server-panel/backup/release-gate-v8.0.0-4bd897c` before upgrade; existing upgrade script also created its automatic backup |
| Production atomic candidate | PASS (real) | `/opt/server-panel/current` switched to `/opt/server-panel/releases/v8.0.0`; `/health` and `/ready` HTTP 200; Panel and Agent active |
| Browser E2E | PASS (real independent Playwright) | Login, Dashboard, Host Workspace, Docker, MCP Connector page (`/plugins`) and AI Assistant passed; Console `0`, PageError `0`, Unexpected HTTP `0`, sensitive response-key hits `0` |
| Production Host | PASS (real) | Online production Linux Host: V4/V7/V8 Host, Docker, AI, MCP and `linux.host.info`, `linux.process.list`, `linux.disk.usage`, `docker.container.list`, `docker.container.status` returned successful results |
| Linux test Host | PASS (real) | SSH to `192.168.64.125` succeeded; `server-panel-v4-agent.service` was restarted once and is `active`/`enabled`; the production `v4-panel.db` row for `web01-64.125` is `online`, Agent `v7.4.0`, with a fresh heartbeat. Panel inventory has 140 rows, monitoring has 29 samples, and Agent inventory refresh audit events are present |
| Rollback drill | PASS (real) | `v8.0.0 -> v7.5.0-440810e -> v8.0.0`; both versions passed health/ready; SQLite integrity was `ok`; users/hosts/agents/tasks remained `10/3/3/25`. Audit rows increased during the acceptance actions, with no business-count changes |
| Security | PASS (scoped) | Production MCP/AI responses were filtered before evidence capture; current `ai_messages` and `system_logs` scans returned zero `password`/`token`/`secret`/`credential` hits; existing AI/MCP redaction tests passed |
| `go test ./...` | PASS | Real execution, including the untracked release tree scanned by `./...` |
| `go vet ./...` | PASS | Real execution |
| `go build ./...` | PASS | Real execution |
| `CGO_ENABLED=1 go test -race ./...` | PASS | Real execution |
| JavaScript syntax | PASS | `node --check` for 101 files under `web/static` and `frontend` |
| Code review | PASS for current candidate | Latest current-HEAD review recorded 0 P0 and 0 P1 findings after generated route binding |
| Merge `feature/v8-architecture-upgrade -> main` | NOT EXECUTED | Blocked by the offline Linux test Host |
| Tag `v8.0.0` | NOT CREATED | Blocked by the offline Linux test Host; no existing tag was changed or deleted |

## Contract hashes

| Hash | Value |
|---|---|
| API Contract | `91335273b89f4af0a113a484559f174dccf0605a39c63fff60ffca1ca96d9df0` |
| Frontend asset | `c618956ce56aa3bca51e598cdd9f32e440e65b9f182fb93bb3a74d9d76d32570` |
| MCP Contract | `d66e0651861f17b27fd0344bc039652557682c96feb477856287bd1ac51ad3cd` |
| API Version | `f258c7237ba639b03eead1290e92ae2edb3f31526a8c32ab21f48d3d3ff78287` |
| Schema | `881cacfc30633ad0828948f887be1b00dce38bc4d4d7e6229a362f4308e048f0` |
| Plugin | `2f8c0c6eb713aae866821a59ce26e3b38307d96e9f15274595c2010d00ca9008` |
| V8 Contract | `98e614c3626142dffc9fe60bb4f3b866a8e687dead8abf97b283a1a2f3b465d6` |

The contract's Docker API is host-scoped: the generated route is
`/api/v8/hosts/{hostId}/docker`, not a standalone `/api/v8/docker` endpoint.
The MCP and AI V8 routes remain under `/api/v8/mcp/*` and `/api/v8/ai/*`.

## Required closure action

The Linux test Host recovery and per-host Docker/MCP/AI checks are complete.
Keep the existing `build/` worktree directory untracked, commit only this
acceptance-document update, then merge the feature branch without force push
and create `v8.0.0`. The current production pointer is already restored to
the validated v8 candidate.

## Linux test Host recovery evidence

- Target: `192.168.64.125` / production Host `web01-64.125`
- Agent service: `active`, `enabled`; tunnel log reported `connected` after the
  restart.
- Production Agent record: `online`, version `v7.4.0`, fresh heartbeat at
  `2026-08-25T05:46:43.949768625Z`.
- Real MCP results: `linux.host.info`, `linux.process.list`, and
  `linux.disk.usage` returned 200 with real CPU, memory, filesystem and
  process data. Docker status returned `installed=true`, `running=true`,
  `status=running`; container/image lists were empty, so container logs were
  not applicable. The API correctly rejected a logs request without a
  container ID with HTTP 400.
- Real AI result: `/api/v8/ai/chat` returned HTTP 200 and a read-only report
  containing the test Host CPU, memory, disk and Docker status.
- Audit evidence: successful `auth.login`, `docker.view`, MCP tool actions,
  V8 API requests, Agent inventory refreshes and `admin.password_reset` were
  present. No permission or route bypass was used.
