# V4: remove remaining panel certificate paths

The V4 application and Agent transport is now consistently HTTP/WS-only across
the Go runtime and the retained legacy compatibility entry point.

- Removed legacy Node HTTPS listener, certificate loading, HTTP-to-HTTPS redirect,
  HSTS emission, and TLS startup requirements.
- Removed legacy Agent bootstrap CA download, SPKI pin, TLS command-line option,
  and certificate context; generated Linux and Windows installers accept only
  an HTTP panel URL.
- Kept HTTPS requirements for unrelated outbound integrations such as AI,
  Prometheus, and webhooks. Those services own their own external transport and
  are not panel certificate management.
- Updated readiness and regression tests to assert that panel certificate
  settings are ignored and that generated Agent commands contain no TLS data.
- Removed the remaining application-level certificate coupling: browser
  terminal, file, upload, and remote-desktop clients derive `ws:` or `wss:`
  from the page boundary, while the Go session cookie stays `HttpOnly` and
  `SameSite=Strict` and becomes `Secure` only for a trusted HTTPS proxy.
- Trusted proxy configuration remains the only source for forwarded client
  address and external HTTPS state. Trusted `X-Forwarded-Proto=https` enables
  Secure cookies and browser/Agent WSS, while the Go listener still has no TLS
  certificate lifecycle.
- The legacy local-credential helper no longer reports HTTPS as a prerequisite;
  it only requires the browser's Web Crypto implementation when that optional
  legacy flow is used.
- The HTTP remote-desktop renderer no longer emits a noVNC secure-context/TLS
  error; the VNC data channel remains authenticated and uses `ws:`.
- Windows Agent artifacts may be hosted at an independent `http://` or
  `https://` URL; only the generated Panel URL is constrained to HTTP.
- Added `/ready`, which checks the configured database, auth/session,
  Agent/tunnel, monitoring, transfer, and remote-desktop runtime dependencies;
  readiness does not inspect certificates or TLS.

Verification is recorded with the implementation commit after the Go and Node
test suites complete.
