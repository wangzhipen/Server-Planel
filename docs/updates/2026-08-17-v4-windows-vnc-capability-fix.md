# V4 Windows VNC Capability Fix

## Fix

- Windows Agent desktop capability now treats a localhost VNC listener as a
  healthy desktop surface. `listening` and `serviceRunning` no longer describe
  only the RDP listener.
- Windows Home never advertises RDP, even if a local process occupies port
  3389. Windows Pro/Server preserves RDP preference while allowing VNC
  fallback.
- TightVNC provisioning now validates the managed machine policy before
  attempting a repeat configuration pass. A ready localhost service with
  loopback-only, VNC authentication, and a configured password no longer
  reports a false provisioning failure or restarts on every heartbeat.

## Verification

- Automated: `go test ./internal/agentclient`, including pure policy tests for
  Windows Home VNC, Pro/Server VNC fallback, RDP preference, and Home RDP
  rejection.
- Real execution: the Windows `ServerPanelV4Agent` service was updated to the
  new Agent build and returned `Running / Automatic` without re-enrollment.
  Its existing Agent ID and Host ID stayed stable.
- Real execution: the Panel reports VNC `supported`, `enabled`,
  `serviceRunning`, `listening`, and provisioning state `ready`; TightVNC
  remains bound to `127.0.0.1:5900`.
