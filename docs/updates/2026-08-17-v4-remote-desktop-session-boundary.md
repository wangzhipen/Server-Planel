# V4 Remote Desktop Session Boundary

This update closes a session-lifetime and renderer correctness gap in the
production Remote Desktop path.

- `POST /api/v4/remote-desktop/connect` now creates a short-lived in-memory
  `RemoteDesktopService` session. Its WSS URL carries only an opaque session
  identifier, never supplied credentials.
- The Agent browser tunnel requires that identifier for VNC and RDP, then
  validates the current user, selected Host, selected protocol, capability,
  and expiry before opening the purpose-bound Agent channel.
- Browser WebSocket close releases the session. An authenticated `DELETE`
  cleanup endpoint handles browser connect failures and page close before WSS
  establishment.
- The production page keeps VNC credentials only in renderer memory and adds
  the RDP username, password, and optional domain inputs required for a future
  renderer. Those values are cleared with the session and are not persisted.
- noVNC implements VNC only. Until a dedicated RDP browser renderer is added,
  choosing RDP fails closed with an explicit status and creates no desktop
  tunnel. Automatic mode falls back to VNC when the Agent reports it, so a
  Windows Pro/Server host with VNC available remains usable. This replaces the
  invalid behaviour of feeding raw RDP bytes to an RFB renderer.

Automated verification performed for this update:

```text
go test ./internal/web ./internal/agenttunnel ./internal/remote
node --check web/static/js/desktop-runtime.js
git diff --check
```

The Windows Home VNC real-machine acceptance is retained from the existing
Phase 3 evidence. A Windows Pro/Server RDP browser desktop is not accepted:
the required browser renderer and a legal target are both unavailable.
