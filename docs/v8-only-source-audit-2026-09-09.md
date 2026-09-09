# V8-only source and build audit (2026-09-09)

## Scope and baseline

- Repository: `D:\1\qoder-main-finalization`
- Branch: `feature/v8-final-hardening`
- Baseline commit: `20297bb fix(v8): enforce software postcondition verification`
- Go module: `github.com/dapenginfo/server-panel-v4`. This is a module identifier only; current V8 imports still use it, so it was not renamed as part of source cleanup.
- The worktree contains untracked local artifacts under `build/`, `data/`, `panel.exe`, and report files. They were not modified or deleted.

Commands used for the dependency audit:

```text
go list ./...
rg -n '/api/v4|/api/v6|/api/v7|/agent/v4|/ws/v4|LegacyBridge|LegacyAdapter|OldClient|OldWebSocket|OldAgentProtocol' cmd internal frontend/src frontend/api web/static
npm run assets:check
```

## Package and timing baseline

The raw `go list ./...` result is 105 packages. It includes 38 packages from untracked historical release directories under `build/` plus the untracked `data` package. The controlled source scope (`cmd/...`, `contracts`, `css`, `internal/...`, `web`) is 68 packages (including the new `cmd/v8onlygate` command). The 105-package number is therefore a workspace artifact count, not a production dependency count (the baseline before adding the gate command was 104).

| Gate | Before cleanup | After audit instrumentation (no deletion) | Evidence |
| --- | ---: | ---: | --- |
| `go list ./...` | 104 packages / 47.14 s | 105 packages / 47.06 s | one package is the new gate command; historical `build/` and `data/` remain pending approval |
| `go test ./... -count=1` | 59.83 s | 57.42 s | baseline `%TEMP%/v8-baseline-20260909-151001.log`; after `%TEMP%/v8-after-audit-20260909-153459.log` |
| `go test -race -p 1 ./... -count=1` | 328.16 s | 318.97 s | baseline `%TEMP%/v8-race-baseline-20260909-151416.log`; after `%TEMP%/v8-race-after-audit-20260909-152927.log` |
| `go build ./...` | 49.99 s | 49.11 s | baseline and after logs above |

The repeatable gate script is `scripts/v8-gates.ps1`. Daily development uses `-Gate fast` (affected Go packages plus React typecheck). `integration` adds normal Go test/vet/build, React tests/build, panel asset checks and contract/manifest gates. `full` adds uncached tests and the serialized race gate. Race is not part of the fast or integration path.

## Dependency classification

| Classification | Verified contents | Evidence and status |
| --- | --- | --- |
| `CURRENT_RUNTIME` | `cmd/panel`, `cmd/agent`, `internal/agent`, `internal/agent/protocol`, `internal/agentclient`, `internal/agenttunnel`, `internal/api`, `internal/service`, `internal/software`, `internal/runtimecontract`, React source and generated V8 clients | Imported by the V8 panel/agent binaries or registered through `internal/web.newV8Gateway`. Keep. |
| `MIGRATION_ONLY` | `internal/migration` and schema upgrade fixtures/tests; the `!V8Only` branch in `internal/web.Server.routes` and the generic legacy fallback in `internal/server.Gateway` | V8 production construction sets `V8Only: true`, so old routes are unreachable from the active gateway. They are still compiled and must be removed or moved behind an explicit migration boundary before the V8-only count can be zero. |
| `TEST_FIXTURE` | `_test.go` files that exercise `/api/v4`, `/api/v6` or `/api/v7`; `deploy/v72-*.cjs`; compatibility smoke tests | Test-only references are excluded from the source gate. Keep only migration/upgrade fixtures; old runtime tests are deletion candidates. |
| `HISTORY_ONLY` | Untracked `build/release-v7.*`, `build/release-v8.0.0`, `build/v86-*` archives and their embedded `css/web` packages | Not tracked by Git and not imported by `cmd/panel`; they inflate `go list ./...` in this worktree. No deletion was performed. |
| `DEAD_CODE` | `web/static/js` (39 files), `web/static/css`, `web/static/generated`, legacy `css` embed and the server-rendered legacy shell/templates | V8 `ServeHTTP` rejects `/static/js`, `/static/css`, `/static/generated` and serves React from `/static/react`. These assets remain physically present and are not referenced by the React entry bundle. Deletion requires the explicit approval described below. |

The V8 source scanner is implemented in `internal/runtimecontract/v8_only.go` and exposed by `cmd/v8onlygate`. It scans only shippable roots (`cmd`, `internal`, `frontend/src`, `frontend/api`, `web/static/react`), ignores tests, migration/fixture/history/vendor directories, ignores comments, and reports deprecated transport markers. The gate is intentionally failing at this checkpoint because the compiled legacy boundary still contains 98 findings in `internal/web` (old handler implementations and the guarded registration block). That is evidence for the deletion list, not an environment block.

## Current deviations requiring one controlled cleanup

1. `internal/web/server.go` still contains the guarded V4/V6/V7 mux registrations and old handler dispatch helpers. The V8 gateway is the active path, but the old code is compiled.
2. `internal/web` still contains the old handler/template files (`ai.go`, `ai_v73.go`, `alerts.go`, `database.go`, `host_backups.go`, `mcp.go`, `settings.go`, `software.go`, `users.go`, `v6_admin.go`, `v7_automation.go`, `v72_maturity.go`, `v74_ecosystem.go`, `runtime_contract.go` and the legacy shell/template files). The React/V8 route registry does not import those handlers.
3. `cmd/panel/main.go` still embeds the `css` package and carries `LegacyRoot`/`LegacyFS` configuration for the disabled shell. `internal/server.Gateway` still has a generic `Legacy` fallback used by compatibility tests.
4. The static tree contains 39 old JavaScript files, generated V4/V7 clients and CSS. The React entry currently references only `index.html`, `assets/index.js`, `assets/index.css` and `assets/chunks/addon-fit.js`; `npm run assets:check` reports no missing or unreferenced current React assets.
5. Untracked historical release folders under `build/` and `data/` are the primary reason `go list ./...` returns 105 packages after adding the gate command (104 at baseline). They are not safe to remove automatically in this Windows worktree.

## V8-only gate output

The new gate is run with:

```text
go run ./cmd/v8onlygate
```

Current result: **FAIL (98 runtime findings)**, concentrated in the compiled legacy `internal/web` boundary described above. Tests, migration fixtures, comments and the gate's own marker declaration are excluded. After the legacy boundary and old static runtime are removed or moved to the explicitly allowed migration/fixture locations, this command must return `v8-only gate: PASS` and become a required CI/release step.

## Pending physical deletion list

The following groups are the exact cleanup targets identified by the scan. No `Remove-Item`, `git rm`, recursive delete or move was executed in this audit:

- The `!V8Only` registration block and legacy fields/fallback in `internal/web/server.go`, `internal/server/gateway.go`, `cmd/panel/main.go` and `css/assets.go`.
- The old `internal/web` handler/template source files listed in deviation 2 and their old-only tests after migration fixtures are retained.
- `web/static/js`, `web/static/css`, `web/static/generated` and old non-React static files; preserve only the React tree and any asset proven to be required by an active V8 page.
- Untracked `build/release-v7.*`, `build/release-v8.0.0`, `build/v86-*`, `data/` and generated local binaries/reports, after confirming they are disposable workspace artifacts.

The repository rule requires approval before physically deleting files on Windows. Please approve this exact grouped list before the next cleanup pass; until then the audit, gate, scripts and documentation remain the safe, reviewable changes.

## Verification state

- **Real execution:** baseline `go list`, normal test and build timings; V8 source scan; React asset check; new gate unit tests.
- **Static checks:** classification and route/import tracing; V8 gate implementation; FAST/INTEGRATION/FULL gate script.
- **Pending:** physical deletion, post-cleanup package/timing comparison, final full race/vet/build and browser acceptance after the deletion pass.
- **External limitation:** Maxwell plugin was unavailable in the previous acceptance round and is recorded as `MAXWELL_UNAVAILABLE`; no Maxwell result is fabricated here.
