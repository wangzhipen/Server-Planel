# V4 Browser Upload Protocol Hardening

Date: 2026-08-17

## Implemented

- Browser uploads to an Agent now use 32 KiB raw chunks, keeping the encoded
  WebSocket payload within the Panel browser-session limit.
- The upload and Files page runtimes wait for the matching Agent acknowledgement
  for each begin, chunk, and finalize request. They report success only after
  Agent-side size and SHA-256 finalization succeeds.
- A 30-second acknowledgement timeout and tunnel-close handling release pending
  browser operations instead of leaving the UI indefinitely busy.
- Agent upload sessions reject offset/sequence mismatches, chunks larger than
  the protocol limit, writes past the declared size, and incomplete finalize.

## Verification

- Automated: `go test ./internal/agentclient ./internal/agenttunnel ./internal/web ./internal/transfer`.
- Static: `node --check web/static/js/production-upload-runtime.js`,
  `node --check web/static/js/files-runtime.js`, and `git diff --check`.
- Not executed: real browser-to-Agent upload during this milestone.

## Still Open

- Direct-host SFTP browser uploads.
- Durable browser upload cancel/reconnect/resume with a Go-owned task record.
- Browser-source versus Agent-result SHA-256 comparison without buffering a
  multi-gigabyte file in browser memory.
- Panel-local and OSS target modes require a securely configured Go service;
  neither is represented as a successful upload today.
