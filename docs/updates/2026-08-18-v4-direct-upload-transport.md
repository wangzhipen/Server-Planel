# V4 Direct Upload Transport

The production Upload page previously hard-coded the Agent file WebSocket for
every selected Host. Direct hosts therefore exposed an upload action that
could never use the Go Direct SFTP handler.

The page now receives `FilesURL` from the authenticated Go page handler and
the thin upload runtime uses that URL without constructing a host transport.
Configured Direct hosts use the existing strict-host-key `/ws/v4/files` SFTP
handler; Agent hosts keep the purpose-bound `/ws/v4/agent` file tunnel.

The initial upload mode is the selected Host transport, rather than the
unconfigured Panel storage mode. Panel and OSS storage remain explicitly
unimplemented and are still listed in the master feature matrix.

Automated verification:

```text
go test ./internal/web -run 'TestTransferPageExposesGoOwnedUploadTransportForSelectedHost|TestUploadRuntimesUseAcknowledgedWebSocketChunks|TestTransferAndRemoteDesktopPagesLoadExistingRuntimes' -count=1
node --check web/static/js/production-upload-runtime.js
git diff --check
```
