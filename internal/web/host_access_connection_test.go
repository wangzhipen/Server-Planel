package web

import (
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gorilla/websocket"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestUpgradedHostSessionIsClosedOnDisableAndCannotReplayInput(t *testing.T) {
	services := NewTestServices()
	store := hosts.NewMemoryRepository(hosts.Host{ID: "owned", Name: "Owned", Address: "192.0.2.1", ConnectionMode: "agent", Enabled: true})
	services.Hosts = hosts.NewAccessResolver(store, nil)
	services.HostManager = hosts.NewService(store)
	panel := NewServer(services)
	var inputs atomic.Int32
	upgrader := websocket.Upgrader{}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			kind, data, err := ws.ReadMessage()
			if err != nil {
				return
			}
			inputs.Add(1)
			if ws.WriteMessage(kind, data) != nil {
				return
			}
		}
	})
	server := httptest.NewServer(panel.v8WebSocketGuard(next))
	defer server.Close()
	login, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws/v8/terminal?hostId=owned"
	headers := http.Header{"Cookie": {(&http.Cookie{Name: sessionCookie, Value: login.Token}).String()}}
	ws, _, err := websocket.DefaultDialer.Dial(url, headers)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err = ws.WriteMessage(websocket.TextMessage, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if _, data, err := ws.ReadMessage(); err != nil || string(data) != "first" {
		t.Fatalf("initial input: %s %v", data, err)
	}
	host, _ := store.Get("owned")
	disabled := false
	if _, err = services.HostManager.UpdateConfigured(context.Background(), host.ID, host, &disabled); err != nil {
		t.Fatal(err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(7 * time.Second))
	if _, _, err = ws.ReadMessage(); err == nil {
		t.Fatal("disabled idle session not closed")
	}
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("session reached read deadline instead of being revoked")
	}
	if inputs.Load() != 1 {
		t.Fatal("revocation replayed input")
	}
	if denied, response, err := websocket.DefaultDialer.Dial(url, headers); err == nil {
		denied.Close()
		t.Fatal("disabled new session admitted")
	} else if response == nil || response.StatusCode != 403 {
		t.Fatalf("new session denial: %v", err)
	}
}

func TestDisabledHostMetadataDoesNotAuthorizeBusinessRoutes(t *testing.T) {
	services := NewTestServices()
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "disabled", Name: "Disabled fixture", Enabled: false, CredentialID: "private-reference"})
	services.Hosts = hosts.NewAccessResolver(repository, nil)
	services.HostManager = hosts.NewService(repository)
	server := NewServer(services)
	login, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path   string
		status int
	}{
		{"/api/v8/hosts", 200}, {"/api/v8/hosts/disabled", 200},
		{"/api/v8/hosts/disabled/workspace", 403}, {"/api/v8/hosts/disabled/capabilities", 403},
		{"/api/v8/hosts/disabled/files/download?path=/tmp/file", 403}, {"/api/v8/hosts/disabled/docker", 403},
	} {
		r := httptest.NewRecorder()
		request := httptest.NewRequest("GET", test.path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: login.Token})
		server.ServeHTTP(r, request)
		if r.Code != test.status {
			t.Fatalf("%s: %d %s", test.path, r.Code, r.Body.String())
		}
		if strings.Contains(r.Body.String(), "private-reference") {
			t.Fatal("credential metadata leaked")
		}
	}
}

func TestHostRevocationRejectsBufferedInputAndClosesIdleConnection(t *testing.T) {
	var permitted atomic.Bool
	permitted.Store(true)
	server, client := net.Pipe()
	defer client.Close()
	guarded := newHostAccessConnection(server, permitted.Load, 10*time.Millisecond)
	defer guarded.Close()
	result := make(chan int, 1)
	go func() { buffer := make([]byte, 32); n, _ := guarded.Read(buffer); result <- n }()
	permitted.Store(false)
	_ = client.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = client.Write([]byte("must not execute"))
	select {
	case n := <-result:
		if n != 0 {
			t.Fatal("revoked input forwarded")
		}
	case <-time.After(time.Second):
		t.Fatal("revoked idle session remains open")
	}
}
