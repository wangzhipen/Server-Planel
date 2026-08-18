# V4 Production Runtime Cutover

## Change

- The Docker image now builds and starts `cmd/panel`; it copies only the Go
  binary, `panelctl`, legacy CSS assets, and the V4 static assets into the
  runtime image. Node and `server/server.js` are no longer production runtime
  dependencies.
- The Docker build context excludes legacy Node sources and local build,
  archive, and executable artifacts; the build stage copies only Go source and
  V4 runtime assets.
- Docker Compose and systemd now set the V4 bind address, SQLite path, static
  asset paths, and a `/health` health check. The proxy terminates TLS while the
  Go process is bound only to its internal network interface.
- Nginx rate-limits the Go form login endpoint and retains long-lived transfer
  and WebSocket proxy timeouts.
- The production environment template and deployment guide now document V4
  credentials, verified Direct SSH keys, local `panelctl` bootstrap, and the
  fail-closed AI configuration.

## Verification

### Static checks

- The deployment files contain no Node runtime command, V3 readiness endpoint,
  or V3 production environment variable reference.
- The locally installed Go toolchain is `go1.26.5`, matching the Docker build
  image major version.

### Environment blocked

- Docker and Docker Compose are not installed in this Windows acceptance
  environment, so `docker compose config` and an image build were not run.
- This change does not deploy or restart the existing local HTTPS Panel,
  Agents, or Windows service.
