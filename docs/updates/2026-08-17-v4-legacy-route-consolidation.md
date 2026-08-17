# V4 Legacy Route Consolidation

Date: 2026-08-17

- The legacy `/ai` and `/agents` page routes no longer render the old pending
  shell. Both redirect to formal Connect, which retains the global Go-backed
  AI assistant and Agent management controls.
- Automated: `go test ./internal/web` and `git diff --check`.
