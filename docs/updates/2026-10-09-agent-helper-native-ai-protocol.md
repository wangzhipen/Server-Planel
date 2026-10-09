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

## Live component verification

web01 now runs the dedicated Agent from `affc30e4979ccedd01e3afb1900d5042e2eb0ab6`, SHA-256 `dc8661b2a9dcb39ad8dbe588e59a34895acbf13973d7af8802f3faee3b34d2fd`. Its non-root identity, NoNewPrivileges, enrolled Host/Agent and allowed roots were verified; legacy Agent and DNS PIDs were unchanged. Backups are under `/var/lib/server-panel-agent-installer/20261009T025850Z-90161`. Panel remains `502b97e`.

Formal production Docker snapshot now reports Agent transport and real daemon 1.13.1, installed/running/writeReady. Create task `9e88d065-acef-4a06-815b-cfb9fc98491b` failed; the target Docker journal records a Docker Hub HTTP timeout. No container was claimed successful. Supervisor install `c565b11d-05d1-4a97-8a20-e19e95e421f4` reached success with version 3.4.0, and the subsequent formal uninstall returned inventory to absent. This is real helper execution, not preflight evidence.

Target systemd 219 rejects the newer `ReadWritePaths` spelling. The installation template now uses the supported `ReadWriteDirectories` alias to retain writable enrollment configuration under ProtectSystem; it does not remove NoNewPrivileges.

The managed-project broker channel now verifies SO_PEERCRED PID against the fixed dedicated V8 systemd MainPID/User, in addition to UID. The Agent disables dumpability; verification also rejects an unprotected old process. Terminal children sharing the account cannot inherit project or software-helper authorization. Project ownership still comes from the authenticated Panel controller, with administrator-only policy changes and the original structural limits. Linux tests cover the permitted main-process channel, same-UID child rejection and shared-account rejection; live project execution remains pending.
## Continued component and product results (2026-10-09)

The dedicated Agent and Docker broker now run source `b56954f878f105e542ba628c3e28471ffd27378c`; production Panel remains `502b97e`, schema 27. The formal `project_policy_get` action succeeded through Agent Tunnel. Live requests from an ordinary same-UID child were denied by both helpers (403), and the Agent remains non-root with NoNewPrivileges. The systemd main-process check uses sensitive `/proc/PID/environ` **metadata only**, matching supported CentOS kernels; it does not read environment contents. Shared legacy services remained unchanged.

Formal Docker lifecycle succeeded using the approved cached mirror image, after the initial Docker Hub timeout. Container `91ee8356ec5c` was created (task `aa2d4ede-b3d8-42ce-abdc-b6c9c8eb3c69`), started, logged, restarted, stopped, started again and removed (task `7a65850f-2fb9-4923-80c7-2dac01e59539`), with each terminal task checked against the real snapshot. The shared image was retained. Supervisor default install and uninstall succeeded with observed version 3.4.0. Earlier failed tasks were not rewritten.

A further real gap is the existing shared Compose 1.18.0 package versus the managed-project V2 CLI. The new catalog provides an independent official amd64 Compose 2.39.4 binary, pinned to SHA-256 `7af95166a730b87e172d4fc9aefea8725d3c6c7327d59149267b452114ddb7d4` from [the upstream release](https://github.com/docker/compose/releases/tag/v2.39.4). Installation uses the existing Artifact/Software task path; the helper verifies a protected copy before making it executable. The broker selects that root-owned binary before invoking a project operation, with no failed-mutation fallback. Shared Docker/Compose packages are not replaced. Uninstall is ownership/checksum guarded and scoped to this managed version. Unknown actual versions fail pinned-install verification.

Signed redirects are allowed only for the exact pinned Compose source to `release-assets.githubusercontent.com`; normal URL/DNS/private-address checks remain, redirects are bounded to five, and URL-bearing transport errors are not persisted in task logs. This is not a general GitHub download or custom-query allowlist.

Windows affected Software/Agent/AI tests and vet passed. On web01, Linux POSIX-shell parsing, artifact pins, version postconditions, writable/symlink executable rejection and Agent process authorization tests passed. These tests do not establish Compose/App Center business success. Root filesystem had 628 MiB available before the next component/candidate group; no cleanup or business deletion was performed.

The immutable AI checkpoint `1cb3b8e` completed the full gate in 1,420.63 seconds (including uncached Go tests and race), after an environment-resource shell-start failure was isolated and corrected by bounded build concurrency. Compose changes are later inputs and require their own final candidate checks. AI host collaboration and the new pinned Compose installation are still pending production validation at this checkpoint; browser visual results remain unverified.

### Agent Application Center transport correction

After the restricted project channel became available, an additional product dispatch defect was found: Application Center preflight/install/payload generation and the Compose executor admitted broker-managed projects only for Direct hosts. Agent hosts therefore skipped policy checks and selected a parallel legacy workspace despite a working project broker.

Both supported transports now use the same structured, authorized broker project path. The existing instance/host association, private volume representation, stable project identity, policy/image/resource checks, file preservation and Docker controller transport selection remain enforced. Unsupported transports are not admitted; broker authorization failure does not fall back to file writes. No service account or host privilege was expanded.

Regression evidence: the added Agent tests first reproduced legacy volume selection, missing policy rejection, disabled managed payload and destructive rollback refusal; after correction, affected deployment/Application Center tests pass. Tests cover install, health, rollback, existing private file preservation and fail-closed broker denial. Production Panel remains 502b97e until the final committed candidate passes the required gate; these tests are not production lifecycle evidence.

### Capability probe native-stream consistency

A captured valid native tool SSE response reproduced a second parser mismatch: the capability probe used the text-only SSE consumer and discarded structured calls even though the chat decoder recognized them. Tool capability validation now uses the same bounded native decoder. Regression rejects a different tool, truncated completion and natural-language imitation, while recognizing the captured structured call. Chat/stream-only capability semantics are unchanged.

The complete 60e3106 release gate passed in 1478.90 seconds, including uncached Go tests, full race, frontend checks and security/contract gates. Only capability probe implementation/test and this document changed afterward; affected AI, service/API tests, AI race and vet are run on the final code. Unchanged full-gate evidence is reused rather than rerunning unaffected full race. Final candidate still requires its fresh manifest/contract/schema/hash release gate and real production checks.

Authorized cleanup: seven exact acceptance test directories under /tmp were checked against process paths/FDs/maps and systemd/config references, then removed. Root available space increased from 609153024 to 810930176 bytes (+201777152 bytes). Active components, Agent enrollment, legacy shared services, configuration and rollback backups were retained. Local test evidence is retained.

### Production follow-up: artifact preflight side effects

Production `543f5f4` deployed with schema 27 unchanged and original `502b97e` retained. Runtime, binary, frontend and manifest identity verified. The Compose 2.39.4 preflight exceeded both the original 60-second observation window and a bounded 150-second diagnostic window; no software install task was created. Source inspection found AgentExecutor.Preflight delegated to Execute with operation=preflight, but Execute staged every non-system artifact except uninstall. That improperly downloaded and transferred an artifact before capability validation (with no persistent task identity). The staging guard now excludes preflight, matching DirectExecutor's read-only probe. A regression verifies authorization is reached without an artifact cache or file stager. Download remains part of the tracked install task.

The production AI case returned genuine status events in 1.047 seconds but failed after the Provider request deadline: request `902fdc46-9213-4045-9fcd-bf3a5b94af8f`, AI_PROVIDER_TIMEOUT at 91,787 ms; total observed 92.266 seconds, no first content or tool_result. Capability probe was separately measured at 143.109 seconds and reported tools=false. A bounded override justified by prior native structured response evidence was used only for this case and revoked afterward. This is not a successful AI host collaboration result; the native parser regression and raw upstream probes do not replace it. No repeated model request or tool_choice candidate experiment was performed.
