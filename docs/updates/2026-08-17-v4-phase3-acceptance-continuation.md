# V4 Phase 3 acceptance continuation

- Transfer coordination now waits for both Agent tunnel `opened` frames before
  starting the bounded file relay. This prevents a transfer from racing the
  Agent-side file session initialization.
- The browser remote desktop adapter passes noVNC a serialized WebSocket URL,
  which is required by the bundled RFB client.
- Automated verification passed with `go test ./...`, `go vet ./...`,
  `go build ./...`, CGO-enabled race tests, JavaScript syntax checks, and
  `git diff --check`.
- Real Windows VNC RFB authentication and framebuffer probes passed. Full
  browser pixel/input acceptance remains environment-blocked by the current
  TightVNC credential encoding and browser test setup. Cross-host 50 MB relay
  remained incomplete while the Linux Agent tunnel was repeatedly resetting;
  no success was claimed for that gate.
