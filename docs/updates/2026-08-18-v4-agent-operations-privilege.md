# V4 Agent Host Operations Privilege Acceptance

## Change

- Linux Agent operations now choose a root-only `operation-helper` through
  `sudo -n`. The normal Agent remains the dedicated unprivileged service user.
- The helper accepts exactly five structured arguments: area, action, service
  name, PID, and confirmation. It validates the existing closed operation
  vocabulary before invoking a fixed Unix command. No shell text, executable
  path, port target, or arbitrary SYSTEM command is accepted from Panel frames.
- `setup-privileged-software` now also installs and validates the root-owned
  `/etc/sudoers.d/server-panel-v4-agent-operations` rule. The existing systemd
  drop-in is retained only for these fixed sudo operations.
- Windows service reload maps to the fixed `Restart-Service` capability,
  because Windows does not expose a separate service reload command.

## Regression Coverage

- Linux operation command selection is asserted to use the bounded helper.
- Helper validation rejects mutations without confirmation.
- Sudoers generation is asserted to address only the fixed helper command.
- Direct and Agent Windows reload command paths are asserted to use
  `Restart-Service`.

## Acceptance Evidence

### Executed

- Before the change, Linux Agent `services.logs` and confirmed service restart
  returned HTTP 502 because the unprivileged service user could not read the
  journal or control systemd.
- Rebuilt and installed the Linux Agent; its root setup validated the new
  sudoers rule. Through Panel -> Agent Tunnel, service logs, `sshd.service`
  reload, and `rsyslog.service` restart returned HTTP 200.
- Rebuilt the Windows Service Agent, uploaded it through the existing bounded
  Agent file protocol with SHA-256 confirmation, and restarted the registered
  service using its preserved configuration. It reconnected with the same
  Agent/Host ID.
- Windows Agent service status and logs returned through the operation tunnel;
  confirmed `w32time` reload returned HTTP 200 through the fixed
  `Restart-Service` mapping.

### Remaining

- Direct-host operations require their own live strict-host-key acceptance.
- Process termination is intentionally not exercised against an arbitrary live
  system process; it remains a confirmed, fixed-PID operation with automated
  coverage.
