# V8-only source cleanup and build audit (2026-09-09)

## Scope

- Repository: `D:\\1\\qoder-main-finalization`
- Branch: `feature/v8-final-hardening`
- Cleanup baseline: `b3a0c93 chore(v8): add source audit and gated build profiles`
- Go module path remains `github.com/dapenginfo/server-panel-v4` by design. It is an import identifier, not a V4 runtime.
- Untracked local `build/`, `data/`, `panel.exe`, `NUL` and report/docx artifacts were preserved.

The dependency audit classified every version-looking reference before deletion. History and migration evidence remain available; executable V8 roots contain only the V8 control plane, Agent, contracts, services, repositories, executors and React assets. The V8-only scanner covers `cmd`, `contracts`, `internal`, `frontend/src`, `frontend/api`, `web/static/generated` and `web/static/react`.

## Classification and physical result

| Classification | Contents | Result |
| --- | --- | --- |
| CURRENT_RUNTIME | `cmd/*`, `contracts`, `internal/*`, `frontend/src`, `frontend/api`, `web/static/react`, current generated V8 contract/client artifacts | Kept and tested |
| MIGRATION_ONLY | `internal/migration`, schema upgrade code and fixtures, compatibility parsing at explicit migration boundaries | Kept; no HTTP/WS dispatch |
| TEST_FIXTURE | migration fixtures and V8-only gate marker fixtures | Kept under test/migration boundaries |
| HISTORY_ONLY | tracked historical docs and untracked release archives under `build/` | Kept as history; not embedded/imported |
| DEAD_CODE | Node `server/` runtime and tests, top-level `js/`, old CSS/static/vendor trees, V7.2 smoke scripts, V7.4-only tests, unused app catalog, core compatibility client alias | Physically removed |

The current V8 contract files under `web/static/generated/` are retained because deployment and Contract Gate consume the generated V8 registry; the removed `core.*` compatibility clients and old static clients are not regenerated.

## Package and timing evidence

`go list ./...` still sees untracked historical release packages in `build/` and the untracked `data` package. The controlled source scope excludes those workspace artifacts.

| Metric | Before cleanup | After physical cleanup | Evidence |
| --- | ---: | ---: | --- |
| Raw package count | 105 | 103 | `go list ./...` |
| Controlled V8 package count | 68 | 66 | `cmd/... + contracts + internal/... + web` |
| `go list ./...` | 47.06 s baseline | 47.49 s | measured locally |
| `go test ./... -count=1` | 57.42 s instrumentation baseline | 62.56 s | measured locally, all tests passed |
| `go build ./...` | 49.11 s instrumentation baseline | 56.42 s | measured locally |
| Race test | 318.97 s prior instrumentation | 254.61 s | `CGO_ENABLED=1 go test -race -p 1 ./... -count=1`，全包通过 |

The package reduction is from removing obsolete Go packages/tests; raw counts remain affected by preserved untracked archives. Daily profiles are in `scripts/v8-gates.ps1`: FAST runs affected Go packages and React typecheck, INTEGRATION adds normal tests/vet/build and frontend checks, FULL adds uncached tests and one serialized race run.

## V8-only gate

`go run ./cmd/v8onlygate` returns **PASS** after cleanup. The scanner covers all shippable source and generated-contract roots, ignores comments/tests/migration/fixture/history/vendor directories, and blocks deprecated API/WS/Agent markers in active runtime code. Retired transport prefixes are centralized in one V8 retirement boundary and return HTTP 410 Gone; no old handler or mux is reachable from `V8Only` server construction.

The deployment scripts now stage only `web/static/react` and the generated V8 contract. They no longer require legacy CSS or `/static/js`, and release manifests identify Agent protocol `v8`.

## Verification state

- **Real execution:** targeted Go tests; `go test ./... -count=1`; `CGO_ENABLED=1 go test -race -p 1 ./... -count=1`; `go vet ./...`; `go build ./...`; package/timing measurements; frontend typecheck/tests/build/panel build/assets check; `go run ./cmd/contractgen`; `go run ./cmd/manifestgen`; `go run ./cmd/contractgate` (hash `1bdf8968ad43ece2b8bc3ff0244ffa02884eda9fe4d095ca853f31d7b05bfc6a`); `go run ./cmd/v8onlygate`; Nginx 1.20.1 catalog artifact checks.
- **Static checks:** import/reference audit, deletion dependency review, deploy-script inspection, generated manifest consistency.
- **Gate result:** Go race/vet/build, frontend typecheck/tests/production build, panel asset check, Contract Gate and V8-only Gate all passed on the current worktree. The serialized race run used `-p 1` to avoid resource contention and completed for every package returned by `go list ./...`.
- **Not executed:** real browser re-validation in this turn and destructive software lifecycle acceptance on `192.168.64.125`; those require an explicitly disposable target and rollback window. Maxwell remains unavailable.
- **External limitation:** Maxwell plugin is unavailable in this session (`MAXWELL_UNAVAILABLE`); no Maxwell result is fabricated.
