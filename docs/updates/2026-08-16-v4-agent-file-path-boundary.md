# V4 Agent File Path Boundary

Windows Agent file operations now have a dedicated canonicalization boundary for the authorized integration root `C:\ServerPanel-V4-Test`.

- Relative paths resolve below the root.
- Unicode file names are preserved.
- Traversal, NUL bytes, other volumes, and paths outside the root are rejected.

This is only the path-security foundation for the forthcoming `purpose=file` and `purpose=transfer` handlers. It does not claim file list, upload, download, chunk transfer, or a production-configurable root as complete.

## Verification

- Executed: focused Windows path and PowerShell tests.
- Executed: `go test ./...`, `go vet ./...`, `go build ./...`, `git diff --check`.
