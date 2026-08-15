# P0 Windows Agent one-command bootstrap

`deploy/agent/install-windows.ps1` is now an idempotent bootstrap entry point. A non-administrator invocation self-elevates once, then downloads and SHA-256 verifies the Agent, performs one-time enrollment, installs or repairs `ServerPanelV4Agent` as an Automatic LocalSystem service, and starts it without a second prompt or enrollment.

Windows Home bootstrap automatically installs TightVNC silently when no local VNC listener exists, configures authentication and a loopback-only `5900` endpoint, and adds an explicit inbound public-port block without disabling Windows Firewall. The Agent startup path also runs the bounded `RemoteDesktopProvisioner`, so service restarts can repair missing managed components.

The Panel enrollment response now includes a generated Windows install command when `PANEL_V4_WINDOWS_AGENT_URI` and `PANEL_V4_WINDOWS_AGENT_SHA256` are configured. The command fetches the signed bootstrap script over HTTPS and passes the one-time token only to that invocation. Existing Agent IDs, Host IDs, and credentials are reused when the config and service already exist.
