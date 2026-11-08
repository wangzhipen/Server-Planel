//go:build windows

package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestUTF8Split(t *testing.T) {
	data := []byte("ab中")
	complete, rest := utf8Split(data[:len(data)-1])
	if string(complete) != "ab" || len(rest) != 2 {
		t.Fatalf("got %q %q", complete, rest)
	}
	complete, rest = utf8Split(data)
	if string(complete) != "ab中" || len(rest) != 0 {
		t.Fatalf("got %q %q", complete, rest)
	}
}

func TestConPTYRunsACommand(t *testing.T) {
	pty, err := startConPTY("cmd.exe /c echo local-shell-ok", 80, 25)
	if err != nil {
		t.Fatal(err)
	}
	defer pty.Close()
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, err := pty.output.Read(buffer)
			out.Write(buffer[:n])
			if err != nil || strings.Contains(out.String(), "local-shell-ok") {
				close(done)
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("no output: %q", out.String())
	}
	if code := pty.Wait(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestLocalShellOverWebSocket(t *testing.T) {
	g := &Gateway{}
	server := httptest.NewServer(http.HandlerFunc(g.serveLocalShell))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws/v8/terminal?hostId=local:cmd", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	var output strings.Builder
	sent := false
	for {
		var frame struct {
			Type     string `json:"type"`
			Data     string `json:"data"`
			ExitCode *int   `json:"exitCode"`
		}
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatalf("read: %v; output %q", err, output.String())
		}
		switch frame.Type {
		case "opened":
			_ = conn.WriteJSON(map[string]any{"type": "resize", "cols": 100, "rows": 30})
			_ = conn.WriteJSON(map[string]any{"type": "ping"})
		case "pong":
			if !sent {
				sent = true
				_ = conn.WriteJSON(map[string]any{"type": "input", "data": "echo gw-shell-%USERNAME%-ok & exit 3\r"})
			}
		case "output":
			output.WriteString(frame.Data)
		case "exit":
			if frame.ExitCode == nil || *frame.ExitCode != 3 {
				t.Fatalf("exit %v", frame.ExitCode)
			}
			if !strings.Contains(output.String(), "-ok") {
				t.Fatalf("output %q", output.String())
			}
			return
		}
	}
}

func TestLocalShellUnknownKind(t *testing.T) {
	if _, err := localShellCommand("bash"); err == nil {
		t.Fatal("expected an error")
	}
	if kinds := localShells(); len(kinds) < 2 || kinds[0] != "powershell" {
		t.Fatalf("kinds %v", kinds)
	}
}
