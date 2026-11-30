module github.com/dapenginfo/server-panel-v4/desktop

go 1.26.5

require (
	github.com/gorilla/websocket v1.5.3
	github.com/wailsapp/go-webview2 v1.0.23
	golang.org/x/crypto v0.59.0
	golang.org/x/sys v0.50.0
)

require github.com/jchv/go-winloader v0.0.0-20210711035445-715c2860da7e // indirect

replace github.com/wailsapp/go-webview2 => ./third_party/go-webview2
