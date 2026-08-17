# V4 Audit Go UI

Date: 2026-08-17

## Implemented

- `/audit` now renders the formal production shell with a Go-backed audit
  table instead of the pending legacy page.
- The existing `/api/v4/audit` endpoint accepts server-side host, action,
  outcome, limit, and offset filters. Member sessions remain scoped to their
  own events on the server.
- The browser runtime provides filter controls, previous/next pagination, and
  CSV export of only the current authorized result page.
- A supplied host filter is re-authorized by `HostAccessResolver`; members
  receive `403` for an unassigned host even when it appears in historical data.
- Pagination uses Go-provided `hasMore` metadata, and CSV cells with a
  formula-leading value are exported as text rather than spreadsheet formulas.

## Verification

- Automated: `go test ./internal/audit ./internal/web`.
- Static: `node --check web/static/js/audit-runtime.js` and `git diff --check`.
- Not executed: live-browser and Windows/Linux audit acceptance.
