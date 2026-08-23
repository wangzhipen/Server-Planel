# V7.2.1 Production Release

Version: `v7.2.1`

Production Commit: `8bc7b24`

Main Commit: `7b31629`

Production: `111.230.247.203:8080`

## Acceptance

| Gate | Result | Evidence |
| --- | --- | --- |
| Atomic Deployment | PASS | Atomic release `/opt/server-panel/releases/v7.2.1-final-20260823T113000Z`; previous release retained. |
| Health | PASS | HTTP 200; version `v7.2.1`; commit `8bc7b24`; database check true. |
| Ready | PASS | HTTP 200; agent, auth session, contract, database, frontend manifest, monitoring, remote desktop, schema and transfer checks true. |
| Browser E2E | PASS | Standalone Playwright covered Login, Dashboard, Servers, Host Workspace, Monitoring, Terminal, Files, Transfer, Software, Services, Processes, Docker, Website, Database, Cron, Network, Backup, Logs, Task Center and AI. Console errors=0, PageError=0, unexpected network=0. |
| Frontend Runtime | PASS | `serverPanelApi` bootstrap object present; footer and page meta show `v7.2.1`; frontend hash `b340df4574b789a5d8347099b86adffab96c6993856a8ca2cfd5cd87a0948a01`. |
| API Contract | PASS | Contract hash `162e167631006fd76f809104f0e2e7323cf2a93ff778033e268ce5e0899df584`; manifest and runtime agree. |
| Agent | PASS | `server-panel-v4-agent.service` active and enabled. |
| Docker | PASS | Existing production Docker acceptance and final ready checks remain green. |
| Website | PASS | Existing production Website acceptance and Browser E2E remain green. |
| Database | PASS | Health/ready database checks true; rollback integrity checks returned `ok`. |
| AI | PASS | Existing Provider, model-call, Host/Docker/Log context and redaction acceptance remains valid after version-only deployment. |
| Rollback | PASS | Real v7.2.1 → v7.2.0 → v7.2.1 switch restored health; users=6, hosts=2, agents=2, tasks=13; SQLite integrity `ok` before, during and after. |
| Security | PASS | No supplied password, API key, token or private-key value found in deployed web, logs, data or tested API responses. |
| Tests | PASS | `go test ./...`, `go vet ./...`, `go build ./...`, `CGO_ENABLED=1 go test -race ./...`, and 38 JavaScript syntax checks passed. |

## Backup

Pre-upgrade backup: `/opt/server-panel/backup/v7.2.1-pre-20260823-113000`.

The manifest contains SHA256-verified database, configuration, Agent binary,
service units and current release archive backups.

## Git Release

The prior `v7.2.0` tag remains unchanged and was not deleted, moved or force
pushed. This release is finalized by commit:

`release(v7.2.1): finalize production release`

Tag: `v7.2.1` (annotated, immutable, pushed with `main`).

## Limitations

- The acceptance admin account exposed one authorized host, so host switching
  was not applicable in Browser E2E.
- `ipmi.service` and `kdump.service` remain unrelated non-blocking failed system
  units; project services are healthy.
- Pre-existing local untracked build/debug artifacts remain outside the release
  commit.
