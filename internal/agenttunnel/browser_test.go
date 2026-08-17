package agenttunnel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gorilla/websocket"
)

type browserAgents struct{}

func (browserAgents) Authenticate(_ context.Context, agentID, credential, hostID string) (agent.Record, error) {
	if agentID != "agent-1" || hostID != "host-1" || credential != "credential" {
		return agent.Record{}, agent.ErrUnauthorized
	}
	return agent.Record{AgentID: agentID, HostID: hostID, Status: "online"}, nil
}
func (browserAgents) ByHost(_ context.Context, hostID string) (agent.Record, error) {
	if hostID != "host-1" {
		return agent.Record{}, agent.ErrHostUnavailable
	}
	return agent.Record{AgentID: "agent-1", HostID: hostID, Status: "online"}, nil
}

func TestBrowserToAgentPowerShellChannelKeepsHostAndSessionBound(t *testing.T) {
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
	defer agentWS.Close()
	go func() {
		var open protocol.TunnelFrame
		if agentWS.ReadJSON(&open) != nil || open.Type != "open" {
			return
		}
		_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "opened", SessionID: open.SessionID})
		var input protocol.TunnelFrame
		if agentWS.ReadJSON(&input) != nil || input.Type != "input" {
			return
		}
		var text string
		_ = json.Unmarshal(input.Payload, &text)
		_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: input.SessionID, Payload: MarshalPayload("echo:" + text)})
	}()
	login, _, err := authService.Login(context.Background(), "operator", "password")
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{}
	headers.Add("Cookie", (&http.Cookie{Name: browserSessionCookie, Value: login.Token}).String())
	browserWS, _, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-1&purpose=powershell", headers)
	if err != nil {
		t.Fatalf("connect browser: %v", err)
	}
	defer browserWS.Close()
	_ = browserWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	var opened protocol.TunnelFrame
	if err = browserWS.ReadJSON(&opened); err != nil || opened.Type != "opened" {
		t.Fatalf("opened=%#v err=%v", opened, err)
	}
	if err = browserWS.WriteJSON(map[string]string{"type": "input", "data": "中文命令"}); err != nil {
		t.Fatal(err)
	}
	var output protocol.TunnelFrame
	if err = browserWS.ReadJSON(&output); err != nil {
		t.Fatal(err)
	}
	var text string
	_ = json.Unmarshal(output.Payload, &text)
	if output.Type != "data" || text != "echo:中文命令" {
		t.Fatalf("output=%#v text=%q", output, text)
	}
}

func TestBrowserFileRequestPreservesAuthorizedSessionAndProtocolFields(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "operator", Username: "operator", Role: "member", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", ConnectionMode: "agent", Enabled: true}, hosts.Host{ID: "host-2", ConnectionMode: "agent", Enabled: true}), map[string][]string{"operator": {"host-1"}})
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
	defer agentWS.Close()
	requestSeen := make(chan protocol.FileRequest, 1)
	go func() {
		var open protocol.TunnelFrame
		if agentWS.ReadJSON(&open) != nil {
			return
		}
		_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "opened", SessionID: open.SessionID})
		var data protocol.TunnelFrame
		if agentWS.ReadJSON(&data) != nil {
			return
		}
		var request protocol.FileRequest
		_ = json.Unmarshal(data.Payload, &request)
		requestSeen <- request
		_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: data.SessionID, Payload: MarshalPayload([]protocol.FileEntry{{Name: "a.txt", Path: "/safe/a.txt"}})})
	}()
	login, _, err := authService.Login(context.Background(), "operator", "password")
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{"Cookie": []string{(&http.Cookie{Name: browserSessionCookie, Value: login.Token}).String()}}
	browserWS, _, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-1&purpose=file", headers)
	if err != nil {
		t.Fatal(err)
	}
	defer browserWS.Close()
	var opened protocol.TunnelFrame
	if err = browserWS.ReadJSON(&opened); err != nil || opened.Type != "opened" {
		t.Fatalf("opened=%#v err=%v", opened, err)
	}
	if err = browserWS.WriteJSON(map[string]any{"type": "file", "request": protocol.FileRequest{Action: "list", Path: "/safe"}}); err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-requestSeen:
		if request.Action != "list" || request.Path != "/safe" {
			t.Fatalf("request=%#v", request)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Agent did not receive file request")
	}
	denied, response, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-2&purpose=file", headers)
	if denied != nil {
		denied.Close()
	}
	if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("denied file session status=%v err=%v", response, err)
	}
	deniedDesktop, desktopResponse, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-2&purpose=vnc", headers)
	if deniedDesktop != nil {
		deniedDesktop.Close()
	}
	if err == nil || desktopResponse == nil || desktopResponse.StatusCode != http.StatusForbidden {
		t.Fatalf("denied desktop session status=%v err=%v", desktopResponse, err)
	}
}
