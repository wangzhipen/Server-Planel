# V4 Local Administration CLI

This update adds the local-only `panelctl` operator entry point for isolated V4 deployments.

## Commands

```text
panelctl --db <isolated-v4.db> admin create --username <name>
panelctl --db <isolated-v4.db> agent enrollment create
```

The administrator password is read only from standard input. Re-running administrator creation leaves an existing account and its password unchanged. Enrollment creation uses the same enrollment repository as the authenticated web flow, emits the plaintext token only to command stdout, and persists only its hash with the existing 15-minute single-use policy.

## Verification

- Executed: `go test ./cmd/panelctl ./internal/auth`
- Executed: `go test ./...`
- Static check: `git diff --check`

No production database, panel process, credentials, or Agent installation was modified by this change.

## Agent Tunnel Foundation

The same update also adds the authenticated outbound Agent WSS foundation and a purpose-bound browser bridge. It has automated coverage for invalid Agent credentials, disconnect cleanup, and browser-to-Agent Chinese text routing for a PowerShell session. Remote file and desktop protocol handlers are not yet included in this slice.
