# V4 Phase 3 final acceptance state

Baseline: `08c3c41`

This is the execution state for the remaining acceptance gates. A box is
checked only when current runtime evidence proves the item.

- [ ] noVNC browser authentication
- [ ] noVNC Windows desktop Canvas
- [ ] noVNC keyboard/mouse/fit/fullscreen/reconnect
- [ ] Linux Agent tunnel stable for five minutes with Monitoring, Shell, and Files
- [ ] Windows to Linux 50 MB transfer
- [ ] Linux to Windows 50 MB transfer
- [ ] transfer size and SHA256 equality
- [ ] transfer cancel
- [ ] transfer resume from a non-zero offset
- [x] Agent disconnect propagates active transfer to `interrupted`
- [ ] interrupted transfer reconnect and resume
- [ ] multi-Agent isolation
- [ ] member-test HostAccess isolation
- [ ] forged hostId/agentId/sessionId/transferId rejection
- [ ] Panel restart recovery
- [ ] full Browser Smoke
- [ ] HTTPS/WSS final regression
- [x] `go test ./...`
- [x] `go vet ./...`
- [x] `go build ./...`
- [x] `CGO_ENABLED=1 go test -race ./...`
- [x] JavaScript syntax checks
- [x] `git diff --check`
- [x] required source changes pushed to `main`

The only permitted environment exception is a real Windows Pro, Enterprise,
or Server RDP desktop when no legal test target is available.
