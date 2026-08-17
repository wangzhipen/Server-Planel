# V4 Connect Go Runtime

## Completed

- Added admin-only `POST /api/v4/credentials`; credentials are encrypted by
  the server and only public metadata is returned.
- Added authorized `GET /api/v4/hosts/:id/agent` for Agent identity, status,
  heartbeat, and capability display.
- Added an ephemeral `POST /api/v4/hosts/test-connection` SSH handshake. It
  requires the configured host-key policy and does not persist credentials or
  Host metadata.
- Connected the formal Servers page buttons to Host CRUD, credential storage,
  monitoring/Agent connectivity checks, all-host checks, and one-time Agent
  enrollment token issuance.
- Removed disabled Connect actions. The browser runtime keeps secrets out of
  localStorage and clears password/private-key fields after save. It restores
  the server-side selected Host, reports offline Agents as unavailable, and
  exposes the original RDP/monitor/Agent metric controls.

## Verification

- `go test ./internal/web`
- `node --check web/static/js/production-connect-runtime.js`
- Web tests cover server-side secret storage/no echo and member Host isolation.

## Remaining

- Live Direct SSH smoke still depends on a configured known-hosts/fingerprint
  policy and the final Linux/Windows acceptance pass.
