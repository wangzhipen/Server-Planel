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

Verification is recorded with the implementation commit after the Go and Node
test suites complete.
