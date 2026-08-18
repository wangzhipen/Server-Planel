# V4 Windows Agent

`deploy/agent/install-windows.ps1` is the supported development installer baseline. It requires an elevated PowerShell session solely because Windows Service installation requires administrator rights. It does not alter ExecutionPolicy, Defender, or SmartScreen; it uses the Panel's HTTP artifact endpoint and verifies the downloaded executable SHA-256 before registration. The one-time enrollment token is entered with `Read-Host -AsSecureString`, not passed on the command line.

The installer provisions `ServerPanelV4Agent` as LocalSystem, stores configuration under `C:\ProgramData\ServerPanel\Agent`, applies SYSTEM/Administrators ACLs, and migrates an existing enrollment in place. It preserves the Agent ID, Host ID and credential while updating the binary and Panel URL. A future uninstall procedure must be explicit and operator-confirmed.

The Windows collector reports into the same `monitoring.Sample` contract as Linux: OS/build, CPU, memory, disks, process count, TCP connections, interface addresses, and top processes. Disk I/O and interface byte/rate counters remain a parity gap and must be completed before a Windows production acceptance claim. It is cross-compiled and static-tested. The installer is not Authenticode signed in this repository. A trusted production code-signing certificate is required to establish SmartScreen reputation; code cannot legitimately suppress that warning.

Windows PowerShell, file transport, and RDP tunnel execution remain pending an authenticated long-lived Agent channel. They must not fall back to WinRM or a public RDP port.

For Service acceptance after a Console Mode registration, use `deploy/agent/install-service-elevated.ps1`. It consumes an existing binary and config only, writes `C:\ServerPanel-V4-Test\service-acceptance.json`, and never accepts enrollment tokens or overwrites an existing service.
