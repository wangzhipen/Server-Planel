# Agent execution and native AI protocol correction

Production baseline remains Panel `502b97ec2fe4ce238ecab2c78ebf28d6309285ea`, schema 27. The web01 dedicated Agent baseline is `037ef6d18dc2c6c2d0e9bcbf5de597d35c7a5709`. This checkpoint describes code and component tests; it is not production business acceptance.

## Confirmed causes

- The dedicated V8 sidecar shares `server-panel-v4-agent` with a legacy unit. That shared account is in the Docker group. The restricted Docker broker authorizes `nobody` and its socket is inaccessible to the sidecar. Shared accounts and legacy services must remain intact.
- Linux Software preflight tests only package-manager presence; real execution invokes sudo inside a `NoNewPrivileges=true` unit. The production supervisor task failed despite `INSTALLABLE` preflight.
- The native AI request sends MCP names directly as model function names. On the same LingYun/gpt-5.5 endpoint, a minimal `host.info` request returned 400 in 3.547s. Changing only the function name to `host_info` returned 200 and a structured call in 3.094s, request ID `a5c2d580-d2ef-4978-972d-bc0d03af242e`. A separate explicit streaming call returned structured tool deltas and `[DONE]` in 4.860s, request ID `852843f8-ef14-4b73-b48c-309fac332674`. These are upstream protocol tests without host data, not production tool execution.

## Code corrections

- The canonical Linux installer delegates to a dedicated V8 installer, preserving enrolled credentials and transport policy. Owned upgrades restart the correct units; explicit sidecar migration preserves the source configuration and binary backup. Existing shared/unowned accounts and broadly privileged groups are rejected.
- A root-owned software helper serves only validated catalog operations over a Unix socket. Peer UID, payload, target, operation, timeout, concurrency, output and cancellation boundaries are enforced. Agent preflight and mutation use this same helper; missing/failed helpers cannot report success. The Agent retains `NoNewPrivileges=true`; no Docker group or general sudo grant is added.
- Model function names use deterministic legal aliases with a request-local canonical mapping. Native JSON and streamed tool responses share the same invocation loop. Incomplete streams, invalid arguments and unregistered calls fail closed. Natural-language imitations are not interpreted as native tool calls.
- Release packaging includes the new installer and software-helper unit. No public V8 contract or database schema changed.
- Explicit V8 sidecar migration pins and validates configured source-owned file roots before granting the dedicated identity ACL access. It rejects symlinks, special files, other ownership and shared named ACLs; original ownership and data remain intact. The Agent uses the host temporary namespace so configured `/tmp` roots remain reachable. The helper keeps its private temporary namespace.
- Rebinding an existing broker requires the verified prior configuration hash and no active Agent/socket client. Unrelated processes using the previous account, including web01 DNS, are preserved.

## Executed verification and remaining work

Windows targeted tests passed for AI, Agent, software helper and deploy packages; targeted vet passed. Linux helper authorization/input/concurrency/cancellation tests, Agent validation/output tests and an installer import followed by repeated upgrade passed on web01 in an isolated filesystem. Temporary test binaries remain under `/tmp/server-panel-agent-boundary-1791513241` and earlier uniquely named test directories; no production service was changed by these tests.

The retained real upstream SSE response is replayed by the AI regression tests. The full loop test checks alias mapping, canonical Host/tool invocation, tool-result return and the second answer. Truncation tests ensure incomplete calls cannot execute or trigger a no-tools success retry.

Production installation, Docker/software tasks and AI host collaboration remain pending at this checkpoint. An additional confirmed gap is that managed project operations in the Docker broker require a root peer: Agent Tunnel Compose/App Center cannot be marked supported merely by rebinding the socket. That authorization boundary requires a product design correction, not removal of the permission check.
