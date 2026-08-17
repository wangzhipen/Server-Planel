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

## Verification

- Automated: `go test ./internal/audit ./internal/web`.
- Static: `node --check web/static/js/audit-runtime.js` and `git diff --check`.
- Not executed: live-browser and Windows/Linux audit acceptance.
