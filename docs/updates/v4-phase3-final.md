# V4 Phase 3 final acceptance state

Baseline: `4e34810`

This is the execution state for the remaining acceptance gates. A box is
checked only when current runtime evidence proves the item.

- [x] noVNC browser authentication
- [x] noVNC Windows desktop Canvas
- [x] noVNC keyboard/mouse/fit/fullscreen/reconnect
- [x] Linux Agent tunnel stable for five minutes with Monitoring, Shell, and Files
- [x] Windows to Linux 50 MB transfer
- [x] Linux to Windows 50 MB transfer
- [x] transfer size and SHA256 equality
- [x] transfer cancel
- [x] transfer resume from a non-zero offset
- [x] Agent disconnect propagates active transfer to `interrupted`
- [x] interrupted transfer reconnect and resume
- [x] multi-Agent isolation
- [x] member-test HostAccess isolation
- [x] forged hostId/agentId/sessionId/transferId rejection
- [x] Panel restart recovery
- [x] full Browser Smoke
- [x] HTTPS/WSS final regression
- [x] `go test ./...`
- [x] `go vet ./...`
- [x] `go build ./...`
- [x] `CGO_ENABLED=1 go test -race ./...`
- [x] JavaScript syntax checks
- [x] `git diff --check`
- [x] required source changes pushed to `main`

The only permitted environment exception is a real Windows Pro, Enterprise,
or Server RDP desktop when no legal test target is available.

Runtime evidence:

- Windows to Linux 50 MiB completed in 8.61 seconds; Linux to Windows completed
  in 3.58 seconds. Both destinations were 52,428,800 bytes with SHA256
  `8565a714dca840f8652c5bae9249ab05f5fb5a4f9f13fbe23304b10f68252da2`.
- A suspended Linux Agent changed an active task to `interrupted` at a persisted
  7 MiB offset. The same task resumed from non-zero offsets and finalized with
  the expected size and checksum.
- The concurrent Windows/Linux soak ran 14 Monitoring, Shell/PowerShell, and
  Files cycles for 308.7 seconds without a tunnel reset or session crossover.
- Browser Smoke covered admin/member login and logout, Host switching,
  Monitoring, Windows PowerShell, Linux Shell, Files upload, Transfer tasks,
  and the Windows VNC renderer. Browser Console reported no errors.
- Final HTTPS/WSS ran on `192.168.64.1:8444`; both Agents reported online agent
  samples and both purpose-bound WSS sessions opened successfully.
