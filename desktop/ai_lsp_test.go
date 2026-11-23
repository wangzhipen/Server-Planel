package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestLSPHelperProcess is the fake language server the client test runs:
// it answers every request with the method it was asked, and a "ping"
// notification with a notification.
func TestLSPHelperProcess(t *testing.T) {
	if os.Getenv("SP_FAKE_LSP") != "1" {
		return
	}
	reader := bufio.NewReader(os.Stdin)
	for {
		length := -1
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				os.Exit(0)
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if value, ok := strings.CutPrefix(line, "Content-Length: "); ok {
				length, _ = strconv.Atoi(value)
			}
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(reader, body); err != nil {
			os.Exit(0)
		}
		var message struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(body, &message)
		var reply []byte
		switch {
		case message.Method == "exit":
			os.Exit(0)
		case len(message.ID) > 0:
			reply, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"echo": message.Method}})
		case message.Method == "ping":
			reply, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "pong", "params": map[string]any{}})
		}
		if reply != nil {
			fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(reply), reply)
		}
	}
}

func lspTestFrame(message any) string {
	body, _ := json.Marshal(message)
	return base64.StdEncoding.EncodeToString(append([]byte("Content-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"), body...))
}

func TestLSPOps(t *testing.T) {
	root := grantTemp(t)
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	bin := filepath.Join(root, "node_modules", ".bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Skip(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "fakels.exe"), data, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SP_FAKE_LSP", "1")
	allowedLSPServers["fakels"] = []string{"-test.run=TestLSPHelperProcess"}
	t.Cleanup(func() { delete(allowedLSPServers, "fakels") })
	ctx := context.Background()
	if _, err := runOp(t, ctx, "lsp.start", map[string]any{"root": root, "lang": "../escape", "candidates": []map[string]any{{"name": "gopls"}}}); err == nil {
		t.Fatalf("expected path traversal lang to be rejected")
	}
	blocked, err := runOp(t, ctx, "lsp.start", map[string]any{"root": root, "lang": "go", "candidates": []map[string]any{{"name": "cmd.exe"}}})
	if err != nil || blocked.(map[string]any)["missing"] != true {
		t.Fatalf("expected non-allowlisted binary to be ignored, got %v %v", blocked, err)
	}
	missing, err := runOp(t, ctx, "lsp.start", map[string]any{"root": root, "lang": "go", "candidates": []map[string]any{{"name": "no-such-server-here"}}})
	if err != nil || missing.(map[string]any)["missing"] != true {
		t.Fatalf("missing server: %v %v", missing, err)
	}
	started, err := runOp(t, ctx, "lsp.start", map[string]any{"root": root, "lang": "go", "candidates": []map[string]any{{"name": "no-such-server-here"}, {"name": "fakels", "args": []string{"-test.run=TestLSPHelperProcess"}}}})
	if err != nil || started.(map[string]any)["server"] != "fakels" {
		t.Fatalf("start: %v %v", started, err)
	}
	t.Cleanup(func() { _, _ = runOp(t, ctx, "lsp.stop", map[string]any{"root": root, "lang": "go"}) })
	exchange := func(data string, ids []int, methods []string) (string, bool) {
		t.Helper()
		out, err := runOp(t, ctx, "lsp.exchange", map[string]any{"root": root, "lang": "go", "data": data, "ids": ids, "methods": methods, "timeout": 10})
		if err != nil {
			t.Fatal(err)
		}
		answer := out.(map[string]any)
		raw, _ := base64.StdEncoding.DecodeString(answer["data"].(string))
		return string(raw), answer["alive"] == true
	}
	got, alive := exchange(lspTestFrame(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "initialize", "params": map[string]any{}}), []int{7}, nil)
	if !alive || !strings.Contains(got, `"echo":"initialize"`) || !strings.HasPrefix(got, "Content-Length: ") {
		t.Fatalf("initialize: %q", got)
	}
	// A notification the panel waits for by method.
	got, _ = exchange(lspTestFrame(map[string]any{"jsonrpc": "2.0", "method": "ping"}), nil, []string{"pong"})
	if !strings.Contains(got, `"method":"pong"`) {
		t.Fatalf("pong: %q", got)
	}
	if _, err := runOp(t, ctx, "lsp.stop", map[string]any{"root": root, "lang": "go"}); err != nil {
		t.Fatal(err)
	}
	out, _ := runOp(t, ctx, "lsp.exchange", map[string]any{"root": root, "lang": "go", "data": "", "timeout": 1})
	if out.(map[string]any)["missing"] != true {
		t.Fatal("stopped server still answers")
	}
	// A folder that was not granted is refused.
	if _, err := runOp(t, ctx, "lsp.start", map[string]any{"root": `C:\Windows`, "lang": "go", "candidates": []map[string]any{{"name": "fakels"}}}); err == nil {
		t.Fatal("ungranted folder accepted")
	}
}

func TestLSPFrames(t *testing.T) {
	frame := func(body string) string { return "Content-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body }
	data := []byte("noise\n" + frame(`{"jsonrpc":"2.0","id":3,"result":null}`) + frame(`{"jsonrpc":"2.0","method":"x"}`) + "Content-Length: 99\r\n\r\n{")
	end, found := lspFrames(data, 0, map[string]bool{"3": true}, nil)
	if !found || end != len(data)-len("Content-Length: 99\r\n\r\n{") {
		t.Fatalf("%d %v", end, found)
	}
	if _, found := lspFrames(data, 0, map[string]bool{"4": true}, map[string]bool{"y": true}); found {
		t.Fatal("matched nothing it waits for")
	}
}
