# V4 Linux Software Helper Acceptance

## Change

- Added the fixed `software-helper` Agent subcommand for Linux package
  installation and removal. It accepts exactly `install|uninstall`, a catalog
  software ID, and `system`; it rejects shell text, extra arguments, unverified
  versions, and arbitrary target directories.
- Linux Agent software requests now invoke the helper through `sudo -n` while
  the normal Agent remains unprivileged. The helper reuses the existing fixed
  package-manager mapping and does not expose arbitrary commands or TCP
  targets.
- Added `setup-privileged-software`, a root-only setup command used by the
  installer. It verifies the root-owned `0755` Agent binary, writes exact
  catalog command entries to the root-owned sudoers file, validates with
  `visudo`, and installs a systemd drop-in setting `NoNewPrivileges=false`
  solely so the fixed sudo command can elevate.

## Regression Coverage

- Helper argument validation rejects shell injection and extra arguments.
- Linux command selection is asserted to use `sudo -n` and the fixed helper
  path.
- Sudoers generation is asserted to contain exact commands without wildcards.
- Existing package-command allowlist and purpose-bound software tunnel tests
  remain green.

## Acceptance Evidence

### Executed

- SSH handshake to `192.168.64.125:22`: `web01-64.125`, `root`, uptime
  confirmed.
- Current Linux Agent binary rebuilt, uploaded, installed, and restarted
  without re-enrollment; service remained `active/enabled`.
- Panel software task `python/system` completed through the Agent Tunnel with
  `success`, `completed`, and progress `100`.
- Remote checks: `visudo -cf` returned `parsed OK`, `NoNewPrivileges=no`, and
  `sudo -n -l` for `server-panel-v4-agent` listed only exact catalog helper
  commands.

### Static Checks

- `go test ./internal/agentclient ./cmd/agent` passed after the change.

### Remaining

- Windows `winget` deployment still needs a supported Windows Pro/Server or
  equivalent live target. The current Windows Home Service context has no
  executable `winget`; a real `python/system` task failed closed with
  `DEPLOYMENT_FAILED`, and Agent PowerShell confirmed the missing command.
  No Windows task was falsely marked complete and no Direct SSH/TCP fallback
  was added.
