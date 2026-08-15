# V4 Transfer resume and lifecycle

The transfer data plane now exposes an explicit server-owned lifecycle: queued, running, paused, interrupted, success, failed, and cancelled. `Start`, `Progress`, `Pause`, `Resume`, `Cancel`, `Fail`, and `Finalize` reject invalid state transitions and finalization cannot mark an incomplete sized task successful.

Agent-to-Agent relay uses bounded 64 KiB frames and resumes from the persisted transferred offset. Agent upload sessions preserve and hash an existing prefix when resumed. The relay compares the destination final SHA-256 when the Agent reports one, so disconnects, destination failures, and checksum mismatches remain non-success outcomes.

The HTTP API is available under both `/api/v4/transfers` and the existing `/api/transfers` UI contract. List, progress, complete, start, resume, and cancel operations all remain user-scoped through the dual-host authorization boundary.
