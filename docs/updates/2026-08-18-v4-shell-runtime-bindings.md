# V4 shell runtime binding repair

Date: 2026-08-18

## Change

The unified legacy shell previously removed every `<main>` opening tag while
extracting page content. That discarded page-level runtime attributes and left
Monitoring, Host Operations, and Remote Desktop HTML present but inert. The
shell now retains the complete rendered `<main>` element and its attributes.

## Verification

- `go test ./...`
- `go vet ./...`
- `go build ./...`
- `CGO_ENABLED=1 go test -race ./...`
- `git diff --check`
- Isolated HTTP Panel: `/monitor`, `/host-operations`, and `/remote-desktop`
  retained their runtime bindings; Agent monitoring current/history and
  Windows Home VNC capability/session cleanup were exercised.

The browser tools blocked local/private HTTP navigation with
`ERR_BLOCKED_BY_CLIENT`; this is recorded as an environment limitation rather
than bypassed in application code. AI provider streaming and Windows
Pro/Server RDP remain environment-blocked as previously documented.
