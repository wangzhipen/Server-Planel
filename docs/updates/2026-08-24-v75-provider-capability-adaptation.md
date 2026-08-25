# V7.5 Provider Capability Adaptation

Date: 2026-08-24

This update continues `feature/v7.5-mcp-framework` without changing the MCP
Connector/Gateway architecture.

## Delivered

- Added SQLite `provider_capabilities` records keyed by provider and model.
- Added provider probes for chat, streaming, native tools, JSON mode and vision.
- Added capability-aware routing between native tools and the safe fallback
  intent loop.
- Added fallback intent validation, MCP Gateway invocation, permission-first
  handling and sensitive-result filtering.
- Added `providerCapabilityHash` to Runtime Contract and browser runtime-change
  detection.
- Added Provider capability status to the existing Settings UI.

## Verification status

- Real local execution: AI, web, migration and runtime-contract Go tests pass;
  JavaScript syntax checks and Contract Gate pass.
- Production: the previous LingYun HTTP 400 tools rejection is documented;
  fresh capability probing and fallback replay against `111.230.247.203:8080`
  remain pending and are not reported as PASS.
