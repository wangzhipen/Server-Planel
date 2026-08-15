# V4 Per-Agent File Policy Foundation

Agent configuration now carries `allowedRoots`, and file path resolution is implemented by `internal/fileaccess.Policy` rather than a hard-coded Windows test path.

The Agent's `purpose=file` channel validates that the session was explicitly opened as a file session before accepting `stat`, `list`, `mkdir`, or `delete`. Each requested path is canonicalized against the Agent-local policy.

This commit deliberately contains no test credentials, test files, database data, or binary artifacts.

## Verification

- Executed: `go test ./...`
- Executed: `go vet ./...`
- Executed: `go build ./...`
- Executed: `git diff --check`
