# V4 browser VNC renderer

The remote desktop page now uses bundled noVNC 1.7.0 RFB core assets rather
than treating browser WebSocket bytes as a diagnostic result. The page keeps
the existing purpose-bound Agent tunnel and renders the decoded framebuffer in
the browser canvas. It supports VNC authentication, raw framebuffer updates,
keyboard and pointer input, fit, fullscreen, reconnect, and disconnect.

The VNC password is supplied only to the active RFB client and is immediately
cleared from the input element. It is not written to URLs, browser storage,
SQLite, audit data, or product logs.

Real-machine protocol verification against the Windows Home TightVNC target
completed ProtocolVersion, security negotiation, authentication, ServerInit
at 1920x1080, and a raw framebuffer update of 8,294,400 bytes. Windows
Pro/Server RDP desktop remains environment-not-available because there is no
legal target in this acceptance environment.
