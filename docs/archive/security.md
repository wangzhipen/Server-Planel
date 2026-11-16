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

- The panel serves HTTPS itself (port 8443): a self-signed certificate made at
  install, a Let's Encrypt certificate over DNS validation, or the
  administrator's own. A reverse proxy in front is still supported with
  allowlisted `X-Forwarded-Proto`.
- Outbound destinations are admin-configured host addresses and env-configured
  AI base URLs only; there is no browser-supplied URL fetch path (SSRF reviewed).
- SSH uses strict known-hosts or pinned SHA-256 fingerprints; no insecure
  host-key fallback exists.

## Browser

- Every response refuses framing (`frame-ancestors 'none'`, `X-Frame-Options: DENY`),
  sets `nosniff` and `Referrer-Policy: same-origin`.
- The sign-in page and the app carry a full Content Security Policy: scripts
  only from the panel or with a per-response nonce, connections only back to
  the panel, no plugins, no `<base>`, forms post only to the panel. Styles
  allow inline values (they can't run code).
- `PANEL_CSP` picks the mode: `enforce` (the default; any value other
  than `report-only` or `off` enforces), `report-only` (the fallback if a page
  breaks: violations go to `/csp-report` and appear once each in the panel log
  as `csp violation: ...`, and nothing is blocked), or `off`. Violations are
  logged in enforce mode too.
- Pages written by the AI assistant are previewed in `/preview-frame`, a
  sandboxed document without same-origin: it can run its own scripts but
  can't read the session or call the API.

## Audit log integrity

- Audit records form a hash chain: each stores its sequence number, the
  previous record's hash and its own HMAC-SHA256 over every stored field. The
  key is derived from `PANEL_CREDENTIAL_ENCRYPTION_KEY`, so write access to
  the database alone is not enough to rebuild the chain after a change.
- Editing, inserting or deleting a record, or deleting the newest ones,
  breaks the chain. Retention removes the oldest records and moves a recorded
  anchor, so what remains still verifies.
- Administrators check it from the audit page ("Check integrity") or
  `GET /api/v8/audit/verify`; the panel also checks once a day and raises a
  critical alert when the chain is broken. A failed check is itself audited.
- Records written before 1.0.0-rc.1 are not chained and are reported as such.
- Changing `PANEL_CREDENTIAL_ENCRYPTION_KEY` makes the existing chain fail
  verification; keep the key with the database backup.

## Systemd hardening

Both `server-panel.service` and `linux-agent.service` set `NoNewPrivileges`,
`PrivateTmp`, `ProtectSystem`, `ProtectHome`, `ProtectKernel*`,
`RestrictSUIDSGID`, and `LockPersonality`; the panel additionally restricts
address families and write paths.

## AI

- The AI assistant fails closed without a configured provider; no key is ever
  sent to the browser. Provider secrets stay in `/etc/server-panel.env`.

## V4.0.1 日志与凭据扫描

- 扫描生产日志与代码：password/token/credential/secret 均不以明文出现在日志、API
  响应或数据库明文中。Agent credential 仅存 SHA-256 hash；enrollment token 一次性
  且仅存 hash；AI API Key 加密存储。
- Agent stdin token 规范化（去 BOM/空白/CRLF）保证注册请求与签发 token 字节一致，
  避免因管道编码差异导致的 401。
