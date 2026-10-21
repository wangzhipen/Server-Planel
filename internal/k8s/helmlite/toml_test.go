package helmlite

import "testing"

func TestToTOML(t *testing.T) {
	got := toTOML(map[string]any{
		"name": "web", "port": 8080, "debug": false, "ratio": 0.5, "tags": []any{"a", "b"}, "skip": nil,
		"server":  map[string]any{"host": "0.0.0.0", "tls": map[string]any{"enabled": true}},
		"rules":   []any{map[string]any{"path": "/"}, map[string]any{"path": "/api"}},
		"odd key": "x",
	})
	want := `debug = false
name = "web"
"odd key" = "x"
port = 8080
ratio = 0.5
tags = ["a", "b"]

[server]
host = "0.0.0.0"

[server.tls]
enabled = true

[[rules]]
path = "/"

[[rules]]
path = "/api"
`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if toTOML("not a map") != "" {
		t.Fatal("a non-map renders empty")
	}
}
