# V4 Production Upload Target Boundary

The formal Go upload page now exposes only the selected Host transport that
is backed by the authenticated Agent Tunnel or strict Direct SFTP handler.
The legacy Panel-storage and OSS controls were removed because this runtime
does not provide Go-owned implementations for those targets; leaving them
clickable would present an operation that always fails.

When the selected Host has no available file transport, Go renders an
unavailable state and keeps only the independent cross-host transfer center;
the browser never presents a file picker that can only fail after selection.

The legacy compatibility shell also keeps page content inside a `div`, so a
page-provided `<main>` remains the only document main element.

Verification:

```text
go test ./internal/web -run 'TestProductionUploadDoesNotExposeUnconfiguredTargets|TestProductionUploadRequiresAnAvailableFileTransport|TestUnifiedShellPreservesPageRuntimeBindings' -count=1
node --check web/static/js/production-upload-runtime.js
git diff --check
```
