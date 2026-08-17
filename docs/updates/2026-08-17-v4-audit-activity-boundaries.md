# V4 Audit Activity Boundaries

Date: 2026-08-17

## Implemented

- Direct WebShell records open and close events only after the WebSocket is
  established.
- The browser-to-Agent bridge records terminal, file, transfer, and remote
  desktop session lifecycle events. Request payloads are not treated as an
  execution result and are never recorded.
- Transfer creation, start, resume, cancellation, and completion record their
  outcome at the Go API boundary. The relay coordinator records its persisted
  success, failure, cancellation, or interruption outcome. High-frequency
  progress updates remain out of the audit stream.
- Remote desktop connection preparation records the negotiated protocol, never
  the credential or renderer payload.
- All new records deliberately omit command contents, file paths, request
  payloads, and credentials.

## Verification

- Automated: Agent file success/failure response correlation, purpose mapping,
  and interrupted relay completion are covered by `go test ./internal/audit
  ./internal/agenttunnel ./internal/terminal ./internal/transfer ./internal/web`.
- Race: `go test -race ./internal/audit ./internal/agenttunnel
  ./internal/terminal ./internal/transfer ./internal/web`.
- Static: `gofmt` and `git diff --check`.
- Not executed: live-browser and Windows/Linux audit acceptance.
