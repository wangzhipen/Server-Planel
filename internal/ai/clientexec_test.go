package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// pipeConn is one end of an in-memory JSON connection.
type pipeConn struct {
	in     chan []byte
	out    chan []byte
	once   *sync.Once
	closed chan struct{}
}

func connPair() (*pipeConn, *pipeConn) {
	a, b := make(chan []byte, 64), make(chan []byte, 64)
	closed, once := make(chan struct{}), &sync.Once{}
	return &pipeConn{in: a, out: b, closed: closed, once: once}, &pipeConn{in: b, out: a, closed: closed, once: once}
}

func (c *pipeConn) ReadJSON(v any) error {
	select {
	case raw := <-c.in:
		return json.Unmarshal(raw, v)
	case <-c.closed:
		return io.EOF
	}
}

func (c *pipeConn) WriteJSON(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	select {
	case <-c.closed:
		return io.EOF
	case c.out <- raw:
		return nil
	}
}

func (c *pipeConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

// fakeClient answers exec frames: echo returns its args, big returns a
// result in chunks, fail fails, slow waits for cancel.
func fakeClient(t *testing.T, conn *pipeConn, deviceID string, cancelled chan<- string) {
	t.Helper()
	_ = conn.WriteJSON(ClientFrame{Type: "hello", Device: &ClientDevice{ID: deviceID, Name: "pc", Ops: []string{"echo"}}})
	go func() {
		for {
			var frame ClientFrame
			if conn.ReadJSON(&frame) != nil {
				return
			}
			switch frame.Type {
			case "cancel":
				if cancelled != nil {
					cancelled <- frame.ID
				}
			case "exec":
				switch frame.Op {
				case "echo":
					_ = conn.WriteJSON(ClientFrame{Type: "result", ID: frame.ID, OK: true, Data: frame.Args})
				case "big":
					encoded, _ := json.Marshal(map[string]string{"text": strings.Repeat("x", 3000)})
					for start := 0; start < len(encoded); start += 1000 {
						_ = conn.WriteJSON(ClientFrame{Type: "chunk", ID: frame.ID, Chunk: string(encoded[start:min(start+1000, len(encoded))])})
					}
					_ = conn.WriteJSON(ClientFrame{Type: "result", ID: frame.ID, OK: true})
				case "fail":
					_ = conn.WriteJSON(ClientFrame{Type: "result", ID: frame.ID, Error: "the folder is not shared"})
				}
			}
		}
	}()
}

func waitDevice(t *testing.T, hub *ClientHub, userID, deviceID string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if _, ok := hub.Device(userID, deviceID); ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("device %s never connected", deviceID)
}

func TestClientHubExec(t *testing.T) {
	hub := NewClientHub()
	server, client := connPair()
	go func() { _ = hub.Serve(context.Background(), "u1", server) }()
	cancelled := make(chan string, 1)
	fakeClient(t, client, "device-0001", cancelled)
	waitDevice(t, hub, "u1", "device-0001")

	var echoed map[string]string
	if err := hub.Exec(context.Background(), "u1", "device-0001", "echo", map[string]string{"a": "b"}, &echoed); err != nil || echoed["a"] != "b" {
		t.Fatalf("echo = %v, %v", echoed, err)
	}
	var big map[string]string
	if err := hub.Exec(context.Background(), "u1", "device-0001", "big", nil, &big); err != nil || len(big["text"]) != 3000 {
		t.Fatalf("chunked result = %d, %v", len(big["text"]), err)
	}
	var execErr *ClientExecError
	if err := hub.Exec(context.Background(), "u1", "device-0001", "fail", nil, nil); !errors.As(err, &execErr) || execErr.Message != "the folder is not shared" {
		t.Fatalf("failure = %v", err)
	}
	// Another user never reaches this device: it waits as if offline.
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := hub.Exec(short, "u2", "device-0001", "echo", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("other user = %v", err)
	}
	if devices := hub.Devices("u2"); len(devices) != 0 {
		t.Fatalf("other user sees %v", devices)
	}
	// A cancelled run cancels the operation on the device.
	slow, stop := context.WithCancel(context.Background())
	go func() { time.Sleep(30 * time.Millisecond); stop() }()
	if err := hub.Exec(slow, "u1", "device-0001", "slow", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("slow = %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("the device was not told to cancel")
	}
}

func TestClientHubWaitsForDevice(t *testing.T) {
	hub := NewClientHub()
	statuses := make(chan string, 4)
	ctx := WithRunStatus(context.Background(), func(status string, _ map[string]any) { statuses <- status })
	done := make(chan error, 1)
	go func() { done <- hub.Exec(ctx, "u1", "device-0002", "echo", map[string]int{"n": 1}, nil) }()
	if status := <-statuses; status != "client_waiting" {
		t.Fatalf("status = %s", status)
	}
	server, client := connPair()
	go func() { _ = hub.Serve(context.Background(), "u1", server) }()
	fakeClient(t, client, "device-0002", nil)
	if err := <-done; err != nil {
		t.Fatalf("after reconnect: %v", err)
	}
	if status := <-statuses; status != "client_back" {
		t.Fatalf("status = %s", status)
	}
}

func TestClientHubDropMidOperation(t *testing.T) {
	hub := NewClientHub()
	server, client := connPair()
	go func() { _ = hub.Serve(context.Background(), "u1", server) }()
	fakeClient(t, client, "device-0003", nil)
	waitDevice(t, hub, "u1", "device-0003")
	go func() { time.Sleep(30 * time.Millisecond); _ = client.Close() }()
	if err := hub.Exec(context.Background(), "u1", "device-0003", "slow", nil, nil); !errors.Is(err, ErrClientGone) {
		t.Fatalf("drop = %v", err)
	}
}

func TestClientHubRejectsBadHello(t *testing.T) {
	hub := NewClientHub()
	server, client := connPair()
	_ = client.WriteJSON(ClientFrame{Type: "hello", Device: &ClientDevice{ID: "bad id!"}})
	if err := hub.Serve(context.Background(), "u1", server); !errors.Is(err, errClientDevice) {
		t.Fatalf("bad hello = %v", err)
	}
}

func TestClientWorkspaces(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	// Twice: the added columns must not fail the second start.
	for i := 0; i < 2; i++ {
		if err := EnsureExtensionSchema(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	service := NewService(db, Config{})
	service.SetExtensionsReady(true)
	host, err := service.SaveWorkspace(ctx, Workspace{UserID: "u1", HostID: "h1", Root: "/srv/app"})
	if err != nil || host.Backend != WorkspaceOnHost || host.DeviceID != "" {
		t.Fatalf("host workspace = %+v, %v", host, err)
	}
	local, err := service.SaveWorkspace(ctx, Workspace{UserID: "u1", Backend: WorkspaceOnClient, DeviceID: "device-0001", Root: `D:\code\shop`})
	if err != nil || local.Backend != WorkspaceOnClient || local.HostID != "client:device-0001" || local.Root != `D:\code\shop` {
		t.Fatalf("client workspace = %+v, %v", local, err)
	}
	// The same folder on another computer is another workspace.
	other, err := service.SaveWorkspace(ctx, Workspace{UserID: "u1", Backend: WorkspaceOnClient, DeviceID: "device-0002", Root: `D:\code\shop`})
	if err != nil || other.ID == local.ID {
		t.Fatalf("second computer = %+v, %v", other, err)
	}
	for _, bad := range []Workspace{
		{UserID: "u1", Backend: WorkspaceOnClient, DeviceID: "device-0001", Root: "/srv/app"},
		{UserID: "u1", Backend: WorkspaceOnClient, DeviceID: "bad id", Root: `C:\x`},
		{UserID: "u1", Backend: "elsewhere", HostID: "h1", Root: "/srv/app"},
		{UserID: "u1", HostID: "h1", Root: `C:\x`},
	} {
		if _, err := service.SaveWorkspace(ctx, bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	found, err := service.Workspace(ctx, "u1", local.ID)
	if err != nil || found.DeviceID != "device-0001" {
		t.Fatalf("read back = %+v, %v", found, err)
	}
	if _, err := service.Workspace(ctx, "u2", local.ID); err == nil {
		t.Fatal("another user read the workspace")
	}
}
