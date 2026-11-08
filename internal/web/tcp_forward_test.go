package web

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestForwardTarget(t *testing.T) {
	cases := []struct {
		target, port, want string
		lan                bool
		ok                 bool
	}{
		{"", "3306", "127.0.0.1:3306", false, true},
		{"localhost", "6379", "127.0.0.1:6379", false, true},
		{"10.0.0.5", "5432", "10.0.0.5:5432", true, true},
		{"::1", "22", "[::1]:22", false, true},
		{"8.8.8.8", "53", "", false, false},
		{"example.com", "80", "", false, false},
		{"", "0", "", false, false},
		{"", "70000", "", false, false},
		{"", "x", "", false, false},
	}
	for _, item := range cases {
		got, lan, problem := forwardTarget(item.target, item.port)
		if (problem == "") != item.ok || got != item.want || lan != item.lan {
			t.Fatalf("%q:%q → %q %v %q", item.target, item.port, got, lan, problem)
		}
	}
}

func TestRelayTCPForward(t *testing.T) {
	// The "host side": an echo server that upper-cases what it reads.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buffer := make([]byte, 1024)
		for {
			count, err := conn.Read(buffer)
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte(strings.ToUpper(string(buffer[:count]))))
		}
	}()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(writer, request, nil)
		if err != nil {
			return
		}
		conn, err := net.Dial("tcp", listener.Addr().String())
		if err != nil {
			_ = ws.Close()
			return
		}
		relayTCPForward(ws, conn)
	}))
	defer server.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	// Text frames are control messages and never reach the connection.
	_ = client.WriteMessage(websocket.TextMessage, []byte("ignored"))
	if err := client.WriteMessage(websocket.BinaryMessage, []byte("select 1")); err != nil {
		t.Fatal(err)
	}
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, data, err := client.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage || string(data) != "SELECT 1" {
		t.Fatalf("relay %d %q %v", kind, data, err)
	}
}
