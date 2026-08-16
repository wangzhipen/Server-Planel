# V4 Phase 3 Final Fix and Acceptance

## Scope

This update closes the remaining Windows Service PowerShell failure and records the final HTTP acceptance run. No new business module was added.

## Fixes

- Windows Agent PowerShell now uses the absolute Windows PowerShell path under `SystemRoot`, which works under the LocalSystem service account whose PATH is not guaranteed.
- PowerShell sessions use `-NoExit` and register stdin before publishing `opened`, preventing an idle-open race and stale session state.
- Agent startup failures emit a generic `error` before `closed`; executable paths and credentials are never exposed.
- Temporary tunnel diagnostics were removed after reproducing the Windows failure.

## Real Acceptance

- Windows Service: `ServerPanelV4Agent` remained Automatic/Running as LocalSystem after binary replacement; the preserved Agent/Host identity reconnected to the HTTP Panel.
- Windows PowerShell: Browser session connected; the Agent returned hostname, `NT AUTHORITY\\SYSTEM`, date, process list, and `ACCEPTANCE_DONE`.
- Windows Files: Browser listed `C:\\ServerPanel-V4-Test` through the Agent file session.
- Linux Shell: Agent Tunnel executed shell commands on `192.168.64.125`; configuration retained `/tmp/server-panel-v4-test` as the allowed root.
- Linux Files: Agent `drives` and `list` frames returned successfully; Browser rendered the test directory after a cache-busted reload.
- Browser: HTTP login, host switching, Terminal connection state, Windows Files, Linux Files, and the Remote Desktop page were exercised. The authenticated Remote Desktop API returned `vnc` and the raw VNC probe completed RFB authentication, `ServerInit` (1920x1080), and a framebuffer update. The in-app browser blocked direct API navigation (`ERR_BLOCKED_BY_CLIENT`) and did not expose the noVNC canvas/WebSocket, so only the browser renderer pixel check remains environment-blocked for this browser surface.

## Automated Checks

- `go test ./...` passed.
- `go vet ./...` passed.
- `go build ./...` passed.
- `CGO_ENABLED=1 go test -race ./...` passed.
- JavaScript `node --check` passed for terminal, files, and remote desktop runtimes.
- `git diff --check` passed.

## Remaining Environment Limitation

No Windows Pro/Enterprise/Server RDP desktop target was available for a real desktop test. RDP capability, tunnel, credential-memory, timeout, and renderer code remain covered by the existing automated suite.
