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
- Scoped Go test/vet/build/race checks and contract work passed locally. A full
  `go test ./...` attempt had one unrelated pre-existing
  `internal/agentclient/TestTerminalDrainsFinalOutputBeforeClosed` timeout;
  the remaining packages passed.
- Production browser control remains blocked; authenticated HTTP/MCP acceptance
  was executed after deployment and is recorded below.

## Earlier recovery verification (2026-08-24)

- Real read-only SSH inspection reached `111.230.247.203` with the existing
  production host-key verification. Before the final recovery upgrade,
  `/opt/server-panel/current` pointed to
  `v7.5.0-2e634a8-r1`; both `server-panel.service` and
  `server-panel-v4-agent.service` are enabled and active, and Panel
  `NRestarts=0` after the recovery restart.
- Public `/health` and `/ready` returned HTTP 200 from commit `2e634a8` during
  that earlier recovery check. Ten consecutive public `/health` probes passed
  in 120–349 ms; that historical response reported schema 8 and the V7.5
  runtime hashes.
- A journal scan after the recovery start (`13:15:42 CST`) found no new
  stack-overflow, panic, fatal-error or segmentation entries. The old
  stack-overflow trace remains historical evidence of the incident that the
  cyclic-result fix addresses.
- Unauthenticated production requests to `/api/v7/mcp/contract`,
  `/api/v7/mcp/tools` and `/api/v7/mcp/invoke` returned HTTP 401 in under one
  second, confirming the authentication boundary without invoking a tool.
- Authenticated MCP, provider capability and fallback were not executed in
  that earlier browser-only run; the final authenticated HTTP results are
  recorded below.

## Final recovery and authenticated acceptance (2026-08-24)

- Atomic upgrade deployed `/opt/server-panel/releases/v7.5.0-687bada` with
  `server-panelctl`, schema 9, and commit `687bada`; `/health` and `/ready`
  returned HTTP 200 and both Panel/Agent services stayed active.
- The local-only recovery CLI generated a terminal-only temporary credential
  for `admin`. The first production login returned 302; reusing that
  credential returned the login page without issuing another session cookie.
  The `admin.password_reset` audit event was present and contains no
  credential material.
- Authenticated real HTTP acceptance passed: Dashboard, MCP contract, Linux
  Host/process/disk tools, Docker list/status/logs, sensitive-field filtering,
  Native AI MCP, and Host A/B permission isolation. A temporary member received
  Host A (HTTP 200) and was denied Host B (HTTP 403) by both MCP and AI Host
  suggestion paths; the member was soft-deleted afterward.
- The production Provider capability probe recorded `chat=true`,
  `stream=true`, `tools=true`, and `json=true`. Native MCP therefore ran for
  the live Provider; a real `tools=false` Provider was not available, so the
  Fallback gate is **NOT APPLICABLE**, not PASS.
- Runtime contract fields matched across `/health`, `/ready`, and authenticated
  `/api/v7/runtime` for version, commit, frontend/API/MCP/provider hashes and
  schema 9.
- Chrome existing-tab claim and fresh navigation, plus the in-app browser
  navigation, timed out before a production page was acquired. Browser
  Console/PageError/Unexpected HTTP counters remain **NOT MEASURED**.

## Final closure attempt (2026-08-24)

- Independent Playwright Chromium authenticated through an SSH port-forward to
  the production listener and verified login, Dashboard, Host Workspace, MCP
  Contract, AI Assistant and a real displayed AI tool result. The run recorded
  `Console=0`, `PageError=0`, and `Unexpected HTTP=0`. This supersedes the
  earlier browser-control environment block above.
- A temporary Mock Provider was created through the authenticated Provider API
  on production and bound only to `127.0.0.1`. Its capability probe returned
  `chat=true`, `stream=true`, `tools=false`, `json=true`, `vision=true`, and
  `fallback=true`. Direct production MCP calls for
  `linux.host.info` and `docker.container.status` both returned HTTP 200.
- The real AI Router did not enter the fallback loop: its production endpoint
  policy rejected the temporary `http://127.0.0.1` Provider with
  `AI endpoint must use HTTPS`. This is recorded as **BLOCKED**, not PASS; the
  Mock observed zero fallback intents and zero fallback result rounds.
- The temporary Provider was removed through the authenticated Provider API,
  and its production Mock process/port was stopped. The capability cache row
  remains because removing it would require a direct production database
  deletion, which was not performed without explicit approval.
- Final local gates passed in the repository: `go test ./... -count=1`,
  `go vet ./...`, `go build ./...`, `CGO_ENABLED=1 go test -race ./...`,
  `go run ./cmd/contractgate`, and 96 JavaScript `node --check` commands.
