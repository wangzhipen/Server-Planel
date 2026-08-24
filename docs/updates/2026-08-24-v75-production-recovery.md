# V7.5 production recovery and MCP safety fix

Date: 2026-08-24  
Branch: `feature/v7.5-mcp-framework`

## Finding

The production host was reachable on TCP 8080, but an earlier health probe
timed out while the panel was restarting. Read-only systemd and journal checks
found repeated panel restarts and a `fatal error: stack overflow` in
`internal/mcp/sensitive.go` while filtering a cyclic MCP result. CPU, memory,
disk, file descriptors, database openers, and network listeners were normal.

The production loopback and public `/health` and `/ready` endpoints returned
HTTP 200 in under one second after the service recovered. The running host was
still on the previous `7b3eb2f12bd9` release at the time of diagnosis, so this
was not recorded as V7.5.0 release acceptance.

## Fix

`FilterSensitive` and `AssertNoSensitiveData` now track active map/slice
containers and fail closed on cycles. A regression test reproduces the former
stack-overflow input and verifies redaction and rejection behavior.

The release scripts were also aligned with the runtime contract's schema 8 so
the staged release manifest cannot report a stale schema during atomic upgrade.

## Verification

- Reproduction before the fix: failed with `fatal error: stack overflow` in
  `filterValue`.
- Targeted MCP regression test after the fix: passed.
- Full Go test, vet, build, race test, JavaScript syntax checks, and contract
  gate: passed locally.
- Production release replay and browser/MCP acceptance: pending.
