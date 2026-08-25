# V8 Release Gate

Date: 2026-08-25

Base: `v7.5.0` / `41a16f5`

Branch: `feature/v8-architecture-upgrade`

## Phase 1 and Phase 2 status

| Gate | Status | Evidence |
|---|---|---|
| Gin router and middleware tests | PASS | `internal/server` tests |
| Host service/repository tests | PASS | `internal/service/host`, `internal/repository/host` |
| V8 Host API tests | PASS | `internal/api`, `internal/web/v8_api_test.go` |
| V4 compatibility | PASS | legacy mux fallback and existing Web tests |
| Contract generation | PASS | `go run ./cmd/contractgen` |
| Runtime contract gate | PASS | `go run ./cmd/contractgate` |
| Full local Go test | PASS | `go test ./... -count=1 -timeout=300s` |
| Go vet | PASS | `go vet ./...` |
| Go build | PASS | `go build ./...` |
| Race test | PASS | `CGO_ENABLED=1 go test -race ./... -count=1 -timeout=360s` |
| JavaScript syntax | PASS | `node --check` for 99 JS files |
| Contract Gate | PASS | `go run ./cmd/contractgate`; hash `d6eaf082949a16ebfc1237b97a9c3969e038f477cb41c1d22a512a3abde31ab2` |
| Code review P0/P1 gate | NOT CLOSED | Standards: 0 hard violations; full V8 Spec gate remains open until Docker/MCP/AI, Browser E2E, and production gray gates are complete |
| Production deployment | NOT EXECUTED | V8 is not deployed to production |
| Browser E2E | NOT EXECUTED | Requires independent Playwright/Chrome validation against staging/test Host |
| Production gray release | NOT EXECUTED | Requires review and Browser E2E approval |
| Docker V8 migration | PASS | `contracts/docker.yaml`, `internal/service/docker`, `internal/api/docker_handler.go` |
| MCP V8 migration | PASS | `contracts/mcp.yaml`, `internal/service/mcp`, `internal/api/mcp_handler.go` |
| AI V8 migration | PASS | `contracts/ai.yaml`, `internal/service/ai`, `internal/api/ai_handler.go` |
| MCP tool contract alignment | PASS | `internal/mcp/contract_test.go` |
| AI native/fallback tool loop | PASS | existing `internal/ai` provider tests through V8 AI service seam |
| Phase 2 compatibility route gate | PASS | `internal/web/contract_routes_test.go` and existing V4/V7 tests |
| `v8.0.0` tag | NOT CREATED | Release is not yet complete |

## Required before v8.0.0

- Review the Phase 2 Docker, MCP, and AI slices and keep their V4/V7
  compatibility evidence green.
- Complete independent Browser E2E against a staging/test Host.
- Verify Runtime Manifest hashes in the built artifact.
- Run `go vet ./...`, `go build ./...`, race tests, `node --check`, and the
  Contract Gate on the release candidate.
- Run code review with zero P0 and zero P1 findings.
- Perform atomic upgrade and production gray validation only after the above
  gates pass.
- Merge without force push and create `v8.0.0` only when all rows are PASS.
