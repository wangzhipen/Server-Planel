# Patched dependencies

`go-webview2` is wailsapp/go-webview2 v1.0.23 with two changes, both in
`pkg/edge/chromium.go`:

1. The library ends the process after reporting any error, including a failed
   focus or resize call on a running window. `SurviveErrors` turns that off once
   the view exists, so such a failure is logged and the client keeps running.
2. `Embed` no longer waits forever. When the environment or controller cannot
   be created, or nothing arrives within `EmbedTimeout` (30 s by default), it
   reports the reason once through the error callback and returns false
   instead of ending the process; late completions are ignored and a failed
   controller is never used while nil. The client closes that window.

To update it, copy the new version here and apply the same changes
(`embed_failure_test.go` covers the second).
