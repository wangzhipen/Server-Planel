# V8 Server Panel Architecture

## Positioning

V8 continues to be a personal and small-team Server Panel. It does not
introduce CMDB, ITSM, ticketing, or enterprise operations workflows.

## Migration rule

V8 is a progressive migration. The existing `internal/web` mux and V4/V7
routes remain the compatibility implementation. New behavior enters through a
small, deep seam:

```text
HTTP request
  -> internal/server Gin Gateway
  -> shared middleware
  -> internal/api transport handler
  -> internal/service business workflow
  -> internal/repository persistence/access adapter
  -> existing V7.5 implementation
```

The Gateway is the HTTP adapter. The Host service is the business module. The
Host repository is an adapter over the existing Host access resolver, so V4 and
V8 use the same permission seam during migration. No database implementation
was duplicated.

## Phase 1 delivered

- Gin Gateway in `internal/server`.
- Request ID, authentication, permission, audit, rate limit, and contract
  middleware.
- `GET /api/v8/hosts` and `GET /api/v8/hosts/:hostId`.
- V4/V7 routes remain available through the legacy mux fallback.
- Host transport handler in `internal/api`.
- Host business service in `internal/service/host`.
- Host access repository adapter in `internal/repository/host`.
- Contract source in `contracts/host.yaml`.
- Generated browser client/types in `frontend/api/generated/`.
- Runtime manifest fields for API version, schema, plugin, V8 contract, MCP,
  and provider capability hashes.

## Next seams

Phase 2 now reuses the same Gateway and middleware for the three core runtime
modules:

1. Docker snapshot, logs, and structured action API.
2. MCP contract, tool registry, connector management, and invoke API.
3. AI provider, conversation, capability, and chat API.

## Phase 2 delivered

- Docker contract in `contracts/docker.yaml`, generated V8 bindings, and the
  `internal/service/docker` plus `internal/api` transport seam.
- MCP contract in `contracts/mcp.yaml`, including built-in tool declarations;
  MCP registry and Gateway execution remain the permission, validation, audit,
  and sensitive-output source of truth behind `internal/service/mcp`.
- AI contract in `contracts/ai.yaml`, generated provider/conversation/chat
  bindings, and the `internal/service/ai` plus `internal/api` transport seam.
- Existing AI capability selection remains authoritative: native provider tool
  calls and the fallback tool loop continue through the existing AI engine.
- V4 Docker/AI and V7 MCP endpoints remain registered and unchanged.
- Phase 2 tests cover service seams, V8 response shapes, MCP contract/tool
  alignment, and compatibility route registration.
- Generated route bindings provide the group-relative Gin paths used by every
  V8 Host, Docker, MCP, and AI registration, so contract route drift is caught
  by the contract and compatibility gates.

Terminal, Files, and Monitoring remain on the stable legacy routes until their
own service/repository seams have tests and a compatibility gate.

## Contract workflow

1. Edit a file in `contracts/`.
2. Run `go run ./cmd/contractgen`.
3. Run `go run ./cmd/manifestgen`.
4. Run `go run ./cmd/contractgate`.
5. Run the API compatibility and Browser E2E gates before any deployment.

The contract gate rejects stale generated routes, static asset hashes, or V8
runtime contract hashes.

## V8.7 Application Center

The Application Center adds a trusted template and instance lifecycle seam on
top of the same Gateway. Its official Registry is separate from the legacy V7
catalog, while installation delegates to the existing Deployment Engine and
structured Docker service. See the four `v8.7-*` Application Center documents
for the schema, lifecycle, security boundary and acceptance ledger.

## V8.8 Backup / Restore / Data Safety

V8.8 adds `internal/backupcenter` as a separate deep module for local file
Artifacts, manifest/SHA-256 verification, policies, controlled download and
conflict-safe restore. Its metadata is persisted in the V8.8 schema while
bytes stay under a server-owned storage root. Backup, verification and restore
use the existing Task Center lifecycle; no second job runner is introduced.

The current code-level completion boundary is intentionally explicit:
database/application executors, object storage, full background cancellation
and live panel maintenance restore remain `MISSING` or `PARTIAL` until real
executors and fixtures are available. See `docs/v8.8-final-acceptance.md`.

## V8.9 Product Completion & Hardening

V8.9 keeps the same progressive architecture while closing product-boundary
risks. React Core now uses the protected `/api/v8/core` contract and `/ws/v8`
transport aliases; the V8 gateway owns authentication, permission, rate limit,
contract and audit middleware before delegating to established business
handlers. The delegation is internal and is not the Gateway Legacy fallback.

Host capabilities expose a server-owned matrix. Agent support is based on
online Agent declarations; Direct support is based on configured executors;
unknown capabilities are not advertised. `internal/runtimepath` resolves
static/kernel/temp/cache/log paths and the release script rebuilds dependencies,
frontend assets and manifests in a fixed order. See the `docs/v8.9-*` audit and
acceptance documents for the external-environment limits.
