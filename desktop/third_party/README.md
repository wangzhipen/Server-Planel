# Patched dependencies

`go-webview2` is wailsapp/go-webview2 v1.0.23 with one change, in
`pkg/edge/chromium.go`: the library ends the process after reporting any error,
including a failed focus or resize call on a running window. `SurviveErrors`
turns that off once the view exists, so such a failure is logged and the client
keeps running. Errors while the view is being created still end the process.

To update it, copy the new version here and apply the same change.
