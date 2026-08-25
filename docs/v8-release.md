# V8 Release Gate

Date: 2026-08-25

Base: `v7.5.0` / `41a16f5`

Branch: `feature/v8-architecture-upgrade`

## Phase 1 status

| Gate | Status | Evidence |
|---|---|---|
| Gin router and middleware tests | PASS | `internal/server` tests |
| Host service/repository tests | PASS | `internal/service/host`, `internal/repository/host` |
| V8 Host API tests | PASS | `internal/api`, `internal/web/v8_api_test.go` |
| V4 compatibility | PASS | legacy mux fallback and existing Web tests |
| Contract generation | PASS | `go run ./cmd/contractgen` |
| Runtime contract gate | PASS | `go run ./cmd/contractgate` |
| Full local Go test | PASS | `go test ./... -count=1` after fallback fix |
| Production deployment | NOT EXECUTED | V8 is not deployed to production |
| Production gray release | NOT EXECUTED | Requires review and Browser E2E approval |
| Docker/MCP/AI V8 migration | PENDING | Separate vertical slices |
| `v8.0.0` tag | NOT CREATED | Release is not yet complete |

## Required before v8.0.0

- Add and test Docker, MCP, and AI V8 slices without changing their V7
  behavior.
- Complete independent Browser E2E against a staging/test Host.
- Verify Runtime Manifest hashes in the built artifact.
- Run `go vet ./...`, `go build ./...`, race tests, `node --check`, and the
  Contract Gate on the release candidate.
- Run code review with zero P0 and zero P1 findings.
- Perform atomic upgrade and production gray validation only after the above
  gates pass.
- Merge without force push and create `v8.0.0` only when all rows are PASS.
