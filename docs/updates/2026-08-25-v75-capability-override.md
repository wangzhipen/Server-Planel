# V7.5 Provider Capability Override

Date: 2026-08-25

This update adds the administrator-only release-gate control requested for
the real LingYun provider. It does not add a Mock Provider or change the MCP
Gateway, permission resolver, Agent, or Host architecture.

## Delivered

- Added schema 10 table `provider_capability_overrides`, keyed by provider and
  model, with reason, operator, creation time, and expiry time.
- Added admin-only GET/POST/DELETE capability-override endpoints.
- Limited overrides to 24 hours and made expired rows inert without removing
  their audit history.
- Applied the effective capability priority `Override > Database Probe >
  Runtime Detection`; only the `tools` boolean is overridden.
- Added audit actions for override creation and deletion and included the
  effective capability in `providerCapabilityHash`.
- Added service and HTTP tests covering admin isolation, expiry, router
  selection, hash restoration, and cleanup.

## Verification status

- Real local execution: targeted Go tests, full `go test ./...`, `go vet ./...`,
  `go build ./...`, Contract Gate, and 96 JavaScript syntax checks passed.
- Production real execution: release `v7.5.0-440810e` passed health/ready;
  LingYun `gpt-5.5` was overridden from `tools=true` to `tools=false`, the
  real CPU/memory and Docker fallback requests passed through MCP and Agent to
  Host A, audit evidence was verified, and the override was deleted so the
  effective capability returned to `tools=true`.
