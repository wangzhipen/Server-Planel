package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// A fake panel end: the test drives it frame by frame.
func execPanel(t *testing.T) (*websocket.Conn, *websocket.Conn) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		accepted <- conn
	}))
	t.Cleanup(server.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return <-accepted, client
}

func readExecFrame(t *testing.T, conn *websocket.Conn) execFrame {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var frame execFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatal(err)
	}
	return frame
}

func TestClientExecChannel(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	clientOps["test.big"] = func(context.Context, *Gateway, json.RawMessage) (any, error) {
		return map[string]string{"text": strings.Repeat("中y", clientExecFrame/2+10)}, nil
	}
	clientOps["test.wait"] = func(ctx context.Context, _ *Gateway, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	defer delete(clientOps, "test.big")
	defer delete(clientOps, "test.wait")

	panel, client := execPanel(t)
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- (&Gateway{}).runClientExec(client, stop) }()

	hello := readExecFrame(t, panel)
	if hello.Type != "hello" || hello.Device == nil || !deviceIDPattern.MatchString(hello.Device.ID) {
		t.Fatalf("hello = %+v", hello)
	}
	if deviceID() != hello.Device.ID {
		t.Fatal("the device ID is not kept")
	}

	_ = panel.WriteJSON(execFrame{Type: "ping"})
	if frame := readExecFrame(t, panel); frame.Type != "pong" {
		t.Fatalf("ping answer = %+v", frame)
	}

	_ = panel.WriteJSON(execFrame{Type: "exec", ID: "e1", Op: "client.echo", Args: json.RawMessage(`{"a":1}`)})
	if frame := readExecFrame(t, panel); frame.Type != "result" || !frame.OK || string(frame.Data) != `{"a":1}` {
		t.Fatalf("echo = %+v", frame)
	}

	_ = panel.WriteJSON(execFrame{Type: "exec", ID: "e2", Op: "no.such.op"})
	if frame := readExecFrame(t, panel); frame.OK || !strings.Contains(frame.Error, "cannot run") {
		t.Fatalf("unknown op = %+v", frame)
	}

	_ = panel.WriteJSON(execFrame{Type: "exec", ID: "e3", Op: "test.big"})
	var assembled strings.Builder
	for {
		frame := readExecFrame(t, panel)
		if frame.Type == "chunk" {
			assembled.WriteString(frame.Chunk)
			continue
		}
		if frame.Type != "result" || !frame.OK || len(frame.Data) != 0 {
			t.Fatalf("big end = %+v", frame)
		}
		break
	}
	var big map[string]string
	if err := json.Unmarshal([]byte(assembled.String()), &big); err != nil || big["text"] != strings.Repeat("中y", clientExecFrame/2+10) {
		t.Fatalf("chunks did not join: %v", err)
	}

	_ = panel.WriteJSON(execFrame{Type: "exec", ID: "e4", Op: "test.wait"})
	time.Sleep(50 * time.Millisecond)
	_ = panel.WriteJSON(execFrame{Type: "cancel", ID: "e4"})
	if frame := readExecFrame(t, panel); frame.ID != "e4" || frame.OK {
		t.Fatalf("cancelled = %+v", frame)
	}

	close(stop)
	select {
	case err := <-done:
		if err != errExecStopped {
			t.Fatalf("stop = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the channel did not stop")
	}
}
