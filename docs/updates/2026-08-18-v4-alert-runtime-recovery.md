# V4 Alert Runtime Recovery

## Change

- Agent offline availability now uses the Agent-reported connection status
  rather than treating every successfully returned cached sample as healthy.
- SQLite keeps WAL mode and a 5-second busy timeout, but no longer forces the
  entire Panel database through one connection. This avoids deadlocking a
  database-backed request behind an open cursor while retaining bounded write
  contention handling.

## Regression Coverage

- `TestEvaluateAllMarksUnavailableAgentAndResolvesOnRecovery` verifies that a
  non-online Agent sample fires an `agent_offline` rule and an online sample
  resolves it.
- `TestOpenConfiguresConcurrentSQLiteAccessAndBusyTimeout` holds a SQLite read
  cursor open and verifies a second read completes, while preserving WAL and
  the busy timeout.
- `TestSQLiteProgressUpdateWaitsForConcurrentWriter` holds a SQLite write lock
  while the real Transfer repository persists an acknowledged progress update,
  verifying the update waits and completes instead of returning `SQLITE_BUSY`.

## Acceptance Evidence

### Executed

- Restarted the isolated HTTPS Panel with the existing acceptance database and
  configuration.
- Confirmed an offline Linux Agent moved its `agent_offline` alert to
  `firing`, then started `server-panel-v4-agent.service` and confirmed the
  same alert became `resolved`.
- Confirmed Linux and Windows current-monitor endpoints both returned
  `source=agent` and `connectionStatus=online` after recovery.

### Static Checks

- Targeted alert, migration, and Transfer regression tests passed before the
  full suite.
- After the final status and transfer regression updates, the full Go test,
  vet, build, race, JavaScript syntax, and diff checks passed again.

### Environment Limits

- This change does not add a Windows Pro/Server RDP desktop target or an AI
  provider configuration; those remain separate acceptance-environment gaps.
