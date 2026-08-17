# V4 Phase 3 P0 blocker fixes

- Agent tunnel disconnects now notify the transfer coordinator. Active tasks
  using the disconnected Agent are cancelled at the relay context and marked
  `interrupted`; explicit user cancellation remains `cancelled`.
- Tunnel supervisor reports connected only after the WebSocket dial succeeds,
  avoiding false connected state during backoff.
- Windows Home VNC provisioning now reapplies the managed loopback,
  authentication, and registry password configuration when an existing
  TightVNC service is detected.
- Real disconnect propagation was verified with a running Windows-to-Linux
  transfer: stopping the Linux Agent changed the task to `interrupted`, and
  restarting the Agent restored online heartbeat.
- TightVNC's supported password command established one credential source of
  truth. Bundled noVNC authenticated, rendered the 1920x1080 Windows desktop,
  accepted keyboard/mouse input, and passed fit/fullscreen/reconnect checks.
- Agent tunnel dispatch now applies bounded backpressure instead of dropping a
  full channel's tail frames. Destination acknowledgements persist resumable
  progress before finalization, and startup converts orphaned running relays to
  interrupted without losing their last confirmed offset.
- The Windows Service now uses the absolute Windows PowerShell path for both
  terminal and monitoring collection. Its live sample timestamp refreshed and
  Process Top memory is normalized to percentage instead of working-set bytes.
- Bidirectional 50 MiB transfers, cancellation, non-zero resume, disconnect
  propagation, a 308.7-second multi-host soak, member HostAccess, Browser Smoke,
  and final HTTPS/WSS regression passed on the real Windows/Linux Agents.
