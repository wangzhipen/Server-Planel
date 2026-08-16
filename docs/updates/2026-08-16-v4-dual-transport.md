# V4 dual development transport

The V4 Panel supports an explicit development HTTP mode with
`PANEL_V4_ENV=development` and `PANEL_V4_ALLOW_HTTP=1`. Without that exact
opt-in, a Panel without a certificate/key refuses to start. Production remains
TLS-only.

Agents accept an HTTP Panel URL only when their registered configuration has
`allowInsecureHTTP=true`; the tunnel resolver then maps HTTP to WS. HTTPS
continues to map to WSS and retains CA/SPKI validation. This is solely for an
isolated local development or acceptance network.

Session cookies are Secure when TLS is configured and remain HttpOnly,
SameSite Strict, and path-scoped in both modes. HTTP mode does not place
credentials or sessions in URLs or browser storage.
