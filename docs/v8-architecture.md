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

The next vertical slices should reuse the same Gateway and middleware:

1. Docker read-only API.
2. MCP contract/tools API.
3. AI provider/runtime API.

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
