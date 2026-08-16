# V4 Phase 3 final integration acceptance

## Completed in this run

- Remote desktop tunnel frames now carry RFB bytes in a dedicated binary field; JSON control payloads remain separate.
- TightVNC on the Windows Home target is authenticated, loopback-enabled, loopback-only, and still listens only on `127.0.0.1:5900`. The RFB handshake returns security types through the local listener.
- Windows Service SCM integration is implemented in the Agent entry point. Console and Service execution share the same AgentCore.
- The elevated service installer stages the existing registered configuration under `C:\ProgramData\ServerPanel\Agent` so LocalSystem can read it without re-enrollment.

## Real checks

- `ServerPanelV4Agent`: Running, Automatic, LocalSystem.
- Panel monitoring for the Windows Host: `source=agent`, `connectionStatus=online`; the same Agent ID and Host ID were retained.
- Agent tunnel: service mode established outbound Panel connections and restored the Windows Host heartbeat.
- TightVNC listener: `127.0.0.1:5900`; `LoopbackOnly=1`, `AllowLoopback=1`, `UseVncAuthentication=1`.
- Windows Pro/Server RDP desktop remains unexecuted because no legal Pro/Server test target is available.

## Automated checks

The final verification run includes `go test ./...`, `go vet ./...`, `go build ./...`, `CGO_ENABLED=1 go test -race ./...`, and `git diff --check`. Results are recorded in the task handoff.
