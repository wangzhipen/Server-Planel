package agenttunnel

import (
	"context"
	"encoding/json"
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

func TestBrowserRuntime(t *testing.T) {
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
		t.Fatal(err)
	}
	waitAgentOnline(t, tunnel, "agent-1")
	defer agentWS.Close()
	resizeSeen := make(chan protocol.TunnelFrame, 1)
	go func() {
		var open protocol.TunnelFrame
		if agentWS.ReadJSON(&open) != nil {
			return
		}
		_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "opened", SessionID: open.SessionID})
		var resize protocol.TunnelFrame
		if agentWS.ReadJSON(&resize) == nil {
			resizeSeen <- resize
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
		t.Fatal(err)
	}
	defer browserWS.Close()
	_ = browserWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	var opened protocol.TunnelFrame
	if err = browserWS.ReadJSON(&opened); err != nil || opened.Type != "opened" {
		t.Fatalf("opened=%#v err=%v", opened, err)
	}
	if err = browserWS.WriteJSON(map[string]any{"type": "resize", "cols": 101, "rows": 33}); err != nil {
		t.Fatal(err)
	}

	select {
	case frame := <-resizeSeen:
		var dimensions struct{ Cols, Rows int }
		if frame.Type != "resize" || json.Unmarshal(frame.Payload, &dimensions) != nil || dimensions.Cols != 101 || dimensions.Rows != 33 {
			t.Fatalf("resize frame=%#v dimensions=%#v", frame, dimensions)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("browser terminal resize was not forwarded to the Agent")
	}
}
