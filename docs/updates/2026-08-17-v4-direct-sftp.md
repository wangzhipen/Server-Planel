# V4 Direct SFTP Boundary

The Go panel now exposes Direct-host file management through
`/ws/v4/files`, backed by the standard SFTP subsystem on the existing strict
SSH connection. It is not a generic TCP proxy and is not enabled merely
because a host is Direct.

Enable a Direct host explicitly with the server-only environment variable:

```text
PANEL_V4_DIRECT_ALLOWED_ROOTS=linux-host=/srv/server-panel|/var/www
```

Each entry is `host-id=root|root`, with entries separated by semicolons or
newlines. Remote root paths must be absolute. The handler authenticates the
browser session, binds the URL host ID to the server-side selected host,
uses `DirectResolver` for HostAccess and encrypted credential lookup, and
uses the configured SSH host-key callback before opening SFTP.

The supported browser protocol is list, stat, mkdir, rename, move, delete,
upload, download, and SHA-256 finalization. Existing remote symlinks are
canonicalized before containment checks. Failed or disconnected uploads only
remove their server-created temporary file; existing target files are never
overwritten.

The Direct SFTP download response now JSON-encodes each binary chunk before it
is sent through the shared Agent file frame. This prevents raw bytes from
being treated as an invalid `json.RawMessage` and disconnecting the browser
WebSocket during downloads.

Automated boundary, production-page wiring, and an end-to-end SFTP
WebSocket round trip pass on Windows and Unix path forms. A real configured
Direct Linux SFTP target still needs final acceptance before this row can be
marked complete.
