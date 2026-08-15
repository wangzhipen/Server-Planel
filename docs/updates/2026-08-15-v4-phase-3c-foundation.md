# V4 Phase 3C Foundation

## Real execution

- Local Windows host: Windows 10 Home China, build 19045, non-administrator process.
- The opt-in Windows CIM/performance-counter collector integration test passed on this host.
- `C:\ServerPanel-V4-Test\test.txt` was created as the only local test artifact; no user files were accessed.

## Implemented foundation

- `internal/agentsession` is the single lifecycle boundary for Agent operations. It authorizes the Host, requires the Agent to be online, binds a random session to user/host/agent/purpose, rejects cross-user access, and supports Agent-disconnect cleanup.

## Environment constraints

- Installing `ServerPanelV4Agent` requires an elevated Administrator PowerShell session and cannot be truthfully claimed from the current process.
- Windows 10 Home does not provide a supported native RDP Host. No attempt was made to bypass that restriction.
- PowerShell, remote files, transfer, bidirectional Agent tunnel, and RDP renderer are not yet accepted; they require the next implementation slice and real administrative test execution.
