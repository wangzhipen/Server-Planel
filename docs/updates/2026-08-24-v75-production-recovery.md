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

The release scripts were also aligned with the runtime contract's schema 9 so
the staged release manifest cannot report a stale schema during atomic upgrade.

The production recovery path now uses the existing local `server-panelctl`
binary. `admin reset-password --username <name>` requires an absolute,
writable local database file, generates a 15-minute random temporary
credential only on the operator terminal, stores the existing scrypt hash plus
a one-time consumption marker, and records `admin.password_reset` without
credential material. It does not add an HTTP recovery endpoint or bypass the
existing login and permission checks.

## Verification

- Reproduction before the fix: failed with `fatal error: stack overflow` in
  `filterValue`.
- Targeted MCP regression test after the fix: passed.
- Full Go test, vet, build, race test, JavaScript syntax checks, and contract
  gate: passed locally.
- Production release replay and browser/MCP acceptance: pending.

## Recovery verification (2026-08-24)

- Real read-only SSH inspection reached `111.230.247.203` with the existing
  production host-key verification. `/opt/server-panel/current` points to
  `v7.5.0-2e634a8-r1`; both `server-panel.service` and
  `server-panel-v4-agent.service` are enabled and active, and Panel
  `NRestarts=0` after the recovery restart.
- Public `/health` and `/ready` returned HTTP 200 from commit `2e634a8`.
  Ten consecutive public `/health` probes passed in 120–349 ms; the response
  reports `database=true`, `mcp=true`, schema 8 and the V7.5 runtime hashes.
- A journal scan after the recovery start (`13:15:42 CST`) found no new
  stack-overflow, panic, fatal-error or segmentation entries. The old
  stack-overflow trace remains historical evidence of the incident that the
  cyclic-result fix addresses.
- Unauthenticated production requests to `/api/v7/mcp/contract`,
  `/api/v7/mcp/tools` and `/api/v7/mcp/invoke` returned HTTP 401 in under one
  second, confirming the authentication boundary without invoking a tool.
- Authenticated MCP tool invocation, provider capability probing and the
  provider fallback replay remain **NOT EXECUTED** in this run: the available
  production browser tab belongs to another browser-control session and no
  production Panel login credential was supplied to the current run.
