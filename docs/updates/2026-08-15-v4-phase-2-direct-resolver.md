# V4 Phase 2 Direct Resolver

## Delivered

- Added SSH port and credential identity to the V4 Host repository model.
- Added the `remote.DirectResolver` authorization seam.
- Direct resolution authorizes the Host through `HostAccessResolver` before resolving its server-side encrypted credential.
- Agent-mode Hosts return `ErrAgentChannelRequired`; they never fall back to Direct SSH.
- Resolved password and private-key fields remain in memory only and are not rendered or logged.

## Verification

- `go test ./...`: passed.
- `go vet ./...`: passed.
- `go build -o .\\build\\panel.exe .\\cmd\\panel`: passed.
- `git diff --check`: passed.
- `go test -race ./...`: environment-blocked because the installed Go toolchain has `CGO_ENABLED=0`; no source change was made to bypass the race detector.
- Real SSH validation: not executed. Strict host-key verification and the SSH handshake are deliberately not implemented yet.

## Deliberately Not Included

- SSH handshake and host-key verification.
- Terminal ticket/WebSocket handling.
- Monitoring collection and normalization.
- Any V3 or production deployment change.
