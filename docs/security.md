# Security Baseline (v4.0.0)

This document records the security posture verified during final acceptance.
All items below were checked against the running system, not assumed.

## Secrets handling

- No password, token, API key, or private key is embedded in source code.
  Secrets live only in `/etc/server-panel.env` (mode 600, root) and the
  encrypted credential store.
- `PANEL_CREDENTIAL_ENCRYPTION_KEY` is a base64 32-byte key generated at
  install time; it is never written into scripts or the repository.
- The Agent one-time registration token is read from stdin and never persisted.
- Acceptance scan confirmed no secret appears in panel logs, audit records, or
  API responses (`security.panel-log-no-secrets`,
  `security.host-api-no-credential-serialization` PASS).

## Sessions and cookies

- Session cookie `panel_v4_session` is `HttpOnly` and `SameSite=Strict`.
- Logout invalidates the server-side session.
- CSRF surface is limited: mutating endpoints require the authenticated session
  plus JSON bodies; the login form is same-site.

## Authorization

- Role-based Host access via `hosts.AccessResolver`; member accounts are denied
  unassigned Hosts on HTTP, WS, and page routes (verified 403).
- Forged identifiers (host/transfer/task/rule/conversation) are rejected.
- Direct SFTP enforces server-owned roots; path traversal and symlink escape
  are rejected (verified).

## Transport

- The Go listener is HTTP/WS only and loads no TLS material; TLS is terminated
  by a trusted reverse proxy with allowlisted `X-Forwarded-Proto`.
- Outbound destinations are admin-configured host addresses and env-configured
  AI base URLs only; there is no browser-supplied URL fetch path (SSRF reviewed).
- SSH uses strict known-hosts or pinned SHA-256 fingerprints; no insecure
  host-key fallback exists.

## Systemd hardening

Both `server-panel.service` and `linux-agent.service` set `NoNewPrivileges`,
`PrivateTmp`, `ProtectSystem`, `ProtectHome`, `ProtectKernel*`,
`RestrictSUIDSGID`, and `LockPersonality`; the panel additionally restricts
address families and write paths.

## AI

- The AI assistant fails closed without a configured provider; no key is ever
  sent to the browser. Provider secrets stay in `/etc/server-panel.env`.
