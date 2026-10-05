# V1.1 production acceptance runner contract

`prodcheck` is a transport-neutral acceptance runner. It contains no browser,
HTTP, WebSocket, SSH, database, or secret-loading adapter. Calls without an
explicit `Driver` return `UNVERIFIED` offline cases and cannot reach a target.
The repository command only prints that offline plan:

```powershell
go run ./cmd/panel-prod-acceptance -modules auth-session,hosts-credentials,terminal,files,docker,tunnel,monitoring,tasks,transfers,software,ai -source-commit 98aea8229ca2035eea3d354bd4b80a045cd0bc73
```

Use an explicit, platform-approved driver only when the execution environment
allows the requested production test. This package does not define a base URL,
login endpoint client, cookie injector, alternate browser, or SSH command path.
The driver must use the product's normal authentication and module routes,
report the observed runtime identity, and return concrete observations rather
than infer success from HTTP status or task creation.

Long operations must return a task ID. The runner polls only that ID until the
documented terminal state (`success`, `failed`, `cancelled`, `interrupted`) or
the bounded step deadline. A failed/unknown task, wrong owner/host, unverified
version, hash mismatch, tunnel fallback, or incomplete lifecycle cannot pass.
The caller supplies the expected runtime commit, selected host, and user
identities before the adapter is invoked. The observed runtime commit must match
the candidate exactly; an optional expected runtime version is also compared.
Missing target details block execution before a write operation.

The positive assertions require an explicitly observed terminal exit code, a
Docker state read-back after the lifecycle, a monitoring sample no older than
five minutes by default (maximum configurable bound: thirty minutes) compared
with contemporaneous data for the same host, and an AI read-only tool result
whose verified fact is bound to the same host with a SHA-256 evidence reference.
The software case verifies the requested installed version, successful task,
and health check; uninstall is not claimed by this runner.

Each run returns a cleanup inventory. Cleanup is never automatic: the caller
must opt in, and the cleaner receives only resources reported as created by
that same run and owned by the selected test actor. Foreign or unproven resources
are rejected. Cleanup errors stay visible in the report. Cleanup is bounded to
thirty seconds per resource; cancellation and timeout remain visible rather
than being reported as successful deletion. Evidence output omits terminal/file/log content,
redacts secret-like fields, bearer/JWT/common opaque-key values and URL
credentials/query values, bounds strings, and propagates write failures.

Tests use an in-memory fake driver. They validate failure, timeout, expected
permission denial, identity checks, redaction, and cleanup ownership/failure;
these tests are offline framework tests, not production business acceptance.
