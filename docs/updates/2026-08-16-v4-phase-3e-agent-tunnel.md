# V4 Phase 3E Agent Tunnel Recovery

## Changes

- Replaced the anonymous Agent tunnel goroutine with an explicit `TunnelSupervisor`.
- Added observable `disconnected`, `connecting`, `connected`, `backoff`, and `authentication_failed` states with bounded reconnect backoff and last-error reporting.
- Bound supervisor shutdown to the Agent process lifecycle so console and service mode use the same AgentCore path.
- Replaced the Windows performance-counter CPU query with the CIM `LoadPercentage` field, which works on Windows Home without blocking the metrics report.
- Increased the combined Windows identity/metrics report deadline to 45 seconds to accommodate PowerShell/CIM startup latency.

## Real Validation

- Linux Agent rebuilt for `linux/amd64`, restarted as `server-panel-v4-agent.service`, and automatically established heartbeat plus WSS tunnel without a hand-created WSS connection.
- Linux Shell executed `hostname`, `whoami`, `pwd`, and `uptime` through Browser -> Panel -> Agent tunnel.
- Linux file `list` executed through the Agent tunnel under `/tmp/server-panel-v4-test` in the service's isolated temporary namespace.
- Windows Console Agent enrolled once, established heartbeat and automatic tunnel, and reported monitoring data with `source: agent`.
- Windows PowerShell and file listing executed through the Agent tunnel.
- Windows Home capability reported VNC on loopback `127.0.0.1:5900`.

## Remaining Environment Items

- Windows Service installation still requires an elevated UAC action unavailable to the current automation process.
- TightVNC accepted the remote desktop session through the Agent tunnel, but this renderer probe did not receive an RFB banner; a full authenticated VNC renderer check remains pending.
- Windows Pro/Server RDP hardware remains unavailable.
