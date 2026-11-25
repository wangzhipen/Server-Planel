package agenttunnel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gorilla/websocket"
)

// An idle terminal sends nothing; the server must ping the browser so the
// socket is not closed by its read deadline.
func TestBrowserIdleTerminalReceivesServerPings(t *testing.T) {
	previous := browserPingInterval
	browserPingInterval = 20 * time.Millisecond
	defer func() { browserPingInterval = previous }()

	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "operator", Username: "operator", Role: "member", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", ConnectionMode: "agent", Enabled: true}), map[string][]string{"operator": {"host-1"}})
	agents := browserAgents{}
	sessions := agentsession.New(resolver, agents)
	tunnel := New(agents, sessions)
	mux := http.NewServeMux()
	mux.Handle("/agent", tunnel)
	mux.Handle("/browser", &BrowserHandler{Auth: authService, Sessions: sessions, Tunnel: tunnel})
	server := httptest.NewServer(mux)
	defer server.Close()
	base := "ws" + strings.TrimPrefix(server.URL, "http")
	agentWS, _, err := websocket.DefaultDialer.Dial(base+"/agent?agentId=agent-1&hostId=host-1", http.Header{"Authorization": []string{"Agent credential"}})
	if err != nil {
		t.Fatalf("connect Agent: %v", err)
	}
	waitAgentOnline(t, tunnel, "agent-1")
	defer agentWS.Close()
	go func() {
		var open protocol.TunnelFrame
		if agentWS.ReadJSON(&open) != nil || open.Type != "open" {
			return
		}
		_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "opened", SessionID: open.SessionID})
		for {
			if _, _, err := agentWS.ReadMessage(); err != nil {
				return
			}
		}
	}()
	login, _, err := authService.Login(context.Background(), "operator", "password")
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{}
	headers.Add("Cookie", (&http.Cookie{Name: browserSessionCookie, Value: login.Token}).String())
	browserWS, _, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-1&purpose=shell", headers)
	if err != nil {
		t.Fatalf("connect browser: %v", err)
	}
	defer browserWS.Close()
	pings := make(chan struct{}, 8)
	browserWS.SetPingHandler(func(string) error {
		select {
		case pings <- struct{}{}:
		default:
		}
		return browserWS.WriteControl(websocket.PongMessage, nil, time.Now().Add(time.Second))
	})
	go func() {
		for {
			if _, _, err := browserWS.ReadMessage(); err != nil {
				return
			}
		}
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-pings:
		case <-time.After(2 * time.Second):
			t.Fatalf("no server ping after %d pings", i)
		}
	}
}
