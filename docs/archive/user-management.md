# User Management & Authentication (v4.2)

Lightweight user management for the personal/small-team Server Panel. It is not
an enterprise IAM: no organizations, departments, or SSO.

## User model

`users` table: `id, username, password_hash(+salt), role, status, created_at,
updated_at, last_login_at, deleted_at`. Roles are `admin` (full access) and
`member` (only authorized Hosts). Deletion is a soft delete (`deleted_at`) that
keeps historical audit; sessions for a deleted user are invalidated.

## Login flow

Unauthenticated request → `/login` → password check (scrypt, constant-time) →
server-side session created → redirect to the app. Sessions store a hashed
token, user id, expiry, and created time in `sessions`.

- Cookie `panel_v4_session` is `HttpOnly`, `SameSite=Strict`, and `Secure` only
  when the panel runs behind HTTPS (trusted proxy). No token/session is ever
  placed in localStorage.

## Password security

Passwords are hashed with scrypt (salted); never stored in plaintext, never
logged, never returned by any API. Supported operations: create user, admin
reset password, user change own password (requires current password).

## Host authorization

`user_host_permissions` (`id, user_id, host_id, created_at`) is the formal
grant table; legacy `user_host_access` rows are carried forward and still
honored. `admin` sees all Hosts; `member` sees only granted Hosts. The
`HostAccessResolver` enforces this server-side for every Host-scoped API
(Monitoring, Terminal WS, Files, Transfer, RemoteDesktop, Software, Operations,
AI context) — hiding UI buttons is never the only control.

## API (admin only unless noted)

- `GET /api/v4/users` list (browser-safe projection, no password material)
- `POST /api/v4/users` create `{username,password,role}`
- `PUT /api/v4/users/:id` change role/status (last-admin protected)
- `DELETE /api/v4/users/:id` soft delete (last-admin protected)
- `PUT /api/v4/users/:id/password` admin reset
- `PUT /api/v4/users/me/password` self change (verifies current password)
- `GET/POST /api/v4/users/:id/hosts`, `DELETE /api/v4/users/:id/hosts/:hostId`
  grant/revoke Host access (revocation takes effect immediately)
- `/api/users*` is registered as an alias of `/api/v4/users*`.

## Admin/member isolation

- member → `/api/v4/users` and admin surfaces: 403.
- member → unauthorized Host: 403; after grant: allowed; after revoke: 403.
- Forged hostId/session/transferId/agentId/taskId are rejected.

## Audit

Login, logout, create/delete user, change password, change role, grant/remove
Host are audited. Passwords, sessions, tokens, and credentials are never
recorded.

## UI

Settings → 用户管理 reuses the existing production layout, Card/Table/Button
styles (no new framework or design system). It supports list, create, delete,
reset password, change role, enable/disable, and per-user Host grant/revoke.
