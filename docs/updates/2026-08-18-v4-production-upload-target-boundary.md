# V4 Production Upload Target Boundary

The formal Go upload page now exposes only the selected Host transport that
is backed by the authenticated Agent Tunnel or strict Direct SFTP handler.
The legacy Panel-storage and OSS controls were removed because this runtime
does not provide Go-owned implementations for those targets; leaving them
clickable would present an operation that always fails.

The legacy compatibility shell also keeps page content inside a `div`, so a
page-provided `<main>` remains the only document main element.

Verification:

```text
go test ./internal/web -run 'TestProductionUploadDoesNotExposeUnconfiguredTargets|TestUnifiedShellPreservesPageRuntimeBindings' -count=1
node --check web/static/js/production-upload-runtime.js
git diff --check
```
