# V4 HTTP Acceptance Update

The isolated HTTP acceptance runtime was exercised against cloned SQLite state on
`0.0.0.0:8080`. Windows and Linux Agent monitoring data was observed through the
Panel, and the Linux Agent shell tunnel completed hostname, identity, working
directory, uptime, and UTF-8 input checks.

During Service-mode validation, Windows Agent startup could block in the
PowerShell-backed desktop provisioner before opening its Agent tunnel. The Agent
runtime now starts the purpose-bound tunnel first and performs desktop
provisioning from the bounded reporting context, so an unavailable or slow
desktop provisioner cannot prevent core Agent sessions.

The same validation found that Windows PowerShell 5 can save Agent JSON with a
UTF-8 BOM. The loader now accepts that standard Windows encoding, and the
Windows Service adapter stops with a failure status when AgentCore exits instead
of remaining falsely `Running`.

The temporary HTTP database and Agent configuration overrides remain local
acceptance artifacts and are not tracked.
