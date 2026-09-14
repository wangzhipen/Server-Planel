package agentclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

func TestOperationsTCPForwardingUsesLoopbackPolicyAndFullDuplex(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverDone := make(chan struct{})
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			close(serverDone)
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte("welcome"))
		buf := make([]byte, 32)
		_, _ = conn.Read(buf)
		close(serverDone)
	}()
	op := NewOperations(filePolicyForTest())
	frames := make(chan protocol.TunnelFrame, 16)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	payload, _ := json.Marshal(map[string]string{"target": listener.Addr().String()})
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "tcp-1", Purpose: "tcp", Payload: payload}, send)
	select {
	case frame := <-frames:
		if frame.Type != "opened" {
			t.Fatalf("open=%#v", frame)
		}
	case <-time.After(time.Second):
		t.Fatal("tcp open timeout")
	}
	select {
	case frame := <-frames:
		if frame.Type != "data" || string(frame.Binary) != "welcome" {
			t.Fatalf("data=%#v", frame)
		}
	case <-time.After(time.Second):
		t.Fatal("tcp data timeout")
	}
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: "tcp-1", Purpose: "tcp", Binary: []byte("ack")}, send)
	select {
	case <-serverDone:
	case <-time.After(time.Second):
		t.Fatal("tcp server did not receive data")
	}
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "close", SessionID: "tcp-1", Purpose: "tcp"}, send)
}

func filePolicyForTest() fileaccess.Policy { return fileaccess.Policy{} }

func TestOperationsHTTPForwardingPinsValidatedAddress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "" {
			t.Error("HTTP host header was lost")
		}
		_, _ = io.WriteString(w, "http-ok")
	}))
	defer server.Close()
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	lookups := 0
	op := NewOperations(filePolicyForTest())
	op.targets.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		lookups++
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	frames := make(chan protocol.TunnelFrame, 16)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	openPayload, _ := json.Marshal(map[string]string{"target": fmt.Sprintf("localhost:%s", port), "scheme": "http"})
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "http-1", Purpose: "http", Payload: openPayload}, send)
	if frame := <-frames; frame.Type != "opened" {
		t.Fatalf("open=%#v", frame)
	}
	requestPayload, _ := json.Marshal(map[string]string{"method": "GET", "path": "/"})
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: "http-1", Purpose: "http", Payload: requestPayload}, send)
	var body []byte
	for {
		select {
		case frame := <-frames:
			switch frame.Type {
			case "data":
				body = append(body, frame.Binary...)
			case "end":
				if string(body) != "http-ok" {
					t.Fatalf("body=%q", body)
				}
				if lookups != 1 {
					t.Fatalf("expected one DNS validation lookup, got %d", lookups)
				}
				op.Handle(context.Background(), protocol.TunnelFrame{Type: "close", SessionID: "http-1", Purpose: "http"}, send)
				return
			case "error":
				t.Fatalf("http error=%#v", frame)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("http response timeout")
		}
	}
}
