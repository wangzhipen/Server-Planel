//go:build windows

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The panel computes the same fingerprint (internal/ai/extensions_test.go
// keeps these values too): change both together.
func TestAIMCPFingerprintMatchesPanel(t *testing.T) {
	entries := parseAIMCPFile([]byte(`{"mcpServers": {"gh": {"command": "npx", "args": ["-y", "server-github"], "env": {"B": "2", "A": "1"}}, "web": {"url": "https://x.example/mcp", "headers": {"X-Key": "v"}}}}`))
	want := map[string]string{"gh": "5250c7304d5eee54888865b0", "web": "dbe8515c3ba0701266c489a6"}
	for name, entry := range entries {
		if got := entry.fingerprint(); got != want[name] {
			t.Fatalf("%s fingerprint %s, want %s", name, got, want[name])
		}
	}
}

func TestAIMCPRefusesChangedConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".server-panel")
	_ = os.MkdirAll(dir, 0o700)
	if err := os.WriteFile(filepath.Join(dir, "mcp.json"), []byte(`{"mcpServers": {"gh": {"command": "npx", "args": ["-y", "server-github"], "env": {"B": "2", "A": "1"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (aiMCPArgs{Source: "user", Name: "gh", Fingerprint: "5250c7304d5eee54888865b0"}).resolve(); err != nil {
		t.Fatalf("approved config resolves: %v", err)
	}
	if _, _, err := (aiMCPArgs{Source: "user", Name: "gh", Fingerprint: "000"}).resolve(); err != errAIMCPChanged {
		t.Fatalf("a different fingerprint is refused, got %v", err)
	}
	if _, _, err := (aiMCPArgs{Source: "user", Name: "nope", Fingerprint: "x"}).resolve(); err != errAIMCPMissing {
		t.Fatalf("unknown server is refused, got %v", err)
	}
	if _, _, err := (aiMCPArgs{Source: "other", Name: "gh"}).resolve(); err == nil {
		t.Fatal("unknown source is refused")
	}
}

func TestAIMCPOverHTTP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var message map[string]any
		_ = json.NewDecoder(r.Body).Decode(&message)
		if message["id"] == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Mcp-Session-Id", "s1")
		result := map[string]any{}
		switch message["method"] {
		case "initialize":
			result = map[string]any{"serverInfo": map[string]any{"name": "fake"}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "echo", "inputSchema": map[string]any{"type": "object"}}}}
		case "tools/call":
			if r.Header.Get("Mcp-Session-Id") != "s1" || r.Header.Get("X-Key") != "v" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			encoded, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": message["id"], "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "hi"}}}})
			_, _ = w.Write([]byte("event: message\ndata: " + string(encoded) + "\n\n"))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": message["id"], "result": result})
	}))
	defer server.Close()
	m := &aiMCP{entry: aiMCPEntry{URL: server.URL, Headers: map[string]string{"X-Key": "v"}}, waiting: map[int64]chan aiMCPReply{}}
	ctx := context.Background()
	if err := m.initialize(ctx); err != nil || m.name != "fake" {
		t.Fatalf("initialize: %v %q", err, m.name)
	}
	raw, err := m.rpc(ctx, "tools/call", map[string]any{"name": "echo"})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Content []struct{ Text string } `json:"content"`
	}
	if json.Unmarshal(raw, &result) != nil || len(result.Content) != 1 || result.Content[0].Text != "hi" {
		t.Fatalf("call result: %s", raw)
	}
}

// TestMCPHelperProcess is the fake stdio MCP server: before answering a
// tool call it asks the client for a ping and waits for the answer.
func TestMCPHelperProcess(t *testing.T) {
	if os.Getenv("SP_FAKE_MCP") != "1" {
		return
	}
	reader := bufio.NewReader(os.Stdin)
	listings := 0
	send := func(message map[string]any) {
		encoded, _ := json.Marshal(message)
		_, _ = os.Stdout.Write(append(encoded, '\n'))
	}
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			os.Exit(0)
		}
		var message map[string]any
		if json.Unmarshal(line, &message) != nil || message["method"] == nil {
			continue
		}
		switch message["method"] {
		case "initialize":
			send(map[string]any{"jsonrpc": "2.0", "id": message["id"], "result": map[string]any{"serverInfo": map[string]any{"name": "fake-stdio"}}})
		case "tools/list":
			listings++
			params, _ := message["params"].(map[string]any)
			tools := []any{map[string]any{"name": "echo"}}
			if listings == 2 && params["cursor"] == "page-two" {
				tools = append(tools, map[string]any{"name": "second"})
			} else if listings > 1 {
				tools = append(tools, map[string]any{"name": "unexpected-page"})
			}
			// Repeats a tool on page two, then returns the same cursor.
			send(map[string]any{"jsonrpc": "2.0", "id": message["id"], "result": map[string]any{"tools": tools, "nextCursor": "page-two"}})
		case "tools/call":
			send(map[string]any{"jsonrpc": "2.0", "id": "srv-1", "method": "ping"})
			answer, _ := reader.ReadBytes('\n')
			var pong map[string]any
			text := "no pong"
			if json.Unmarshal(answer, &pong) == nil && pong["id"] == "srv-1" && pong["result"] != nil {
				params, _ := message["params"].(map[string]any)
				arguments, _ := params["arguments"].(map[string]any)
				text = "echo " + os.Getenv("FAKE_GREETING") + " " + fmt.Sprint(arguments["msg"])
			}
			send(map[string]any{"jsonrpc": "2.0", "id": message["id"], "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}})
		}
	}
}

func TestAIMCPOverStdio(t *testing.T) {
	root := grantTemp(t)
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	config, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"fake": map[string]any{"command": self, "args": []string{"-test.run=TestMCPHelperProcess"}, "env": map[string]string{"SP_FAKE_MCP": "1", "FAKE_GREETING": "hello"}}}})
	if err := os.MkdirAll(filepath.Join(root, ".server-panel"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".server-panel", "mcp.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}
	fingerprint := parseAIMCPFile(config)["fake"].fingerprint()
	args := map[string]any{"source": "workspace", "root": root, "name": "fake", "fingerprint": fingerprint}
	ctx := context.Background()
	t.Cleanup(func() { _, _ = runOp(t, ctx, "mcp.stop", args) })
	listed, err := runOp(t, ctx, "mcp.tools", args)
	if err != nil {
		t.Fatal(err)
	}
	tools := listed.(map[string]any)["tools"].([]json.RawMessage)
	if listed.(map[string]any)["serverName"] != "fake-stdio" || len(tools) != 2 || !strings.Contains(string(tools[0]), "echo") || !strings.Contains(string(tools[1]), "second") {
		t.Fatalf("tools: %v", listed)
	}
	call := map[string]any{"source": "workspace", "root": root, "name": "fake", "fingerprint": fingerprint, "tool": "echo", "arguments": map[string]any{"msg": "42"}}
	out, err := runOp(t, ctx, "mcp.call", call)
	if err != nil {
		t.Fatal(err)
	}
	raw := out.(map[string]any)["result"].(json.RawMessage)
	if !strings.Contains(string(raw), "echo hello 42") {
		t.Fatalf("call result: %s", raw)
	}
	call["fingerprint"] = "stale"
	if _, err := runOp(t, ctx, "mcp.call", call); err == nil {
		t.Fatal("a stale fingerprint is refused")
	}
}
