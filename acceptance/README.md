# V1.1 Acceptance Lab

This directory defines the disposable, non-production acceptance contract. It
does not contain credentials or a preconfigured target. Copy
`lab.example.yaml` to `lab.local.yaml`, set only non-secret lab metadata, and
provide secrets through the environment or an approved secret store.

Run the reusable harness from the repository root:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/run-v1.1-real-acceptance.ps1 -Phase preflight -OutputRoot $env:TEMP\server-panel-acceptance
```

Available phases are `preflight`, `postgres`, `bootstrap`, `monitoring`,
`agent`, `software`, `offline`, `ai`, `ai-ops`, `kubernetes`, `browser`,
`security`, and `all`. The runner writes a run-scoped `summary.json` and
sanitized evidence under `<OutputRoot>/<run-id>/`.

Phase A only performs read-only inventory by default. After reviewing both
inventories, pass `-CreateMarkers` explicitly to write the role marker on the
two allowlisted disposable hosts; no other destructive operation is implied.

The acceptance-only Go transport (`cmd/panel-acceptance`) supports `inventory`,
`runtime`, `file-smoke`, `marker`, `upload`, and `download`. The `runtime` action
is a fixed read-only probe for service health, local Panel/Prometheus endpoints, Docker,
PostgreSQL catalog status, Agent state, and SQLite file-descriptor evidence.
`file-smoke` is the only bounded write probe: it creates, reads, stats, moves,
and cleans up unique files below `/tmp/server-panel-acceptance`, and records an
outside-root symlink rejection check.

File transfer is restricted to regular
files below `/tmp/server-panel-acceptance`, rejects traversal and symbolic-link
targets, and enforces a 64 MiB limit. Credentials are read only from the
short-lived `SP_ACCEPT_<ALIAS>_USER` and `SP_ACCEPT_<ALIAS>_PASSWORD`
environment variables; they are never written to evidence.

The runner never connects to an unlisted target and refuses destructive phases
unless the lab configuration explicitly states `isProduction: false` and
requires an acceptance marker. A result is `PASS_REAL` only when a real lab
probe has executed. Resource presence is reported separately as
`RESOURCE_DETECTED_REAL`; tests intentionally protected by existing workloads
use `NOT_EXECUTED_PREEXISTING_PROTECTION`. Missing tools, missing resources,
missing marker, or missing lab configuration remain `ENV_LIMITATION`, never
automatic success.

Exit codes:

- `0`: every requested probe is `PASS_REAL`.
- `1`: at least one probe is `FAIL`.
- `2`: the requested phase could not run because the lab is unavailable or unsafe.

The example topology is intentionally Linux-first. Windows, multi-node
Kubernetes, and Maxwell remain optional and must be reported separately.

## Browser REAL Acceptance

The browser phase uses the repository's Playwright runner at
`acceptance/browser/run-browser-acceptance.mjs`. It prefers an already installed
Chrome or Edge executable and does not require the ChatGPT Computer Use kernel.
Set `PANEL_ACCEPTANCE_BASE_URL` to the URL derived from the real web01 runtime,
or let `run-v1.1-real-acceptance.ps1 -Phase browser` derive it from the same
run's sanitized runtime evidence. The runner never guesses a localhost URL or
port. Supply `SP_ACCEPT_WEB01_USER` and `SP_ACCEPT_WEB01_PASSWORD` only through
the process environment; they are never written to summaries, screenshots, or
traces. Without them, the login and authenticated-page checks remain
`ENV_LIMITATION`.

Run the browser phase through the acceptance harness:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/run-v1.1-real-acceptance.ps1 -Phase browser -OutputRoot $env:TEMP\server-panel-acceptance
```

The browser summary records `PASS_REAL`, `FAIL`, and `ENV_LIMITATION` per
business route, checks retired API namespaces, browser console/5xx errors,
credential-like storage names, AI floating UI, and the 1920/1366/1280/768
viewport matrix. It does not mutate hosts, containers, software, files, or
databases. Failure screenshots are redacted before capture and are kept only
under the run-scoped output directory.
