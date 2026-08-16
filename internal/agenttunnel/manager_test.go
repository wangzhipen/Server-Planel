package agenttunnel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/gorilla/websocket"
)

type testAgents struct{ record agent.Record }

func (t testAgents) Authenticate(_ context.Context, agentID, credential, hostID string) (agent.Record, error) {
	if credential != "credential" || agentID != t.record.AgentID || hostID != t.record.HostID {
		return agent.Record{}, agent.ErrUnauthorized
	}
	return t.record, nil
}

type testSessions struct{ closed string }

func (t *testSessions) CloseAgent(id string) { t.closed = id }

func TestTunnelAcceptsOnlyAuthenticatedAgentAndClosesSessionsOnDisconnect(t *testing.T) {
	sessions := &testSessions{}
	manager := New(testAgents{record: agent.Record{AgentID: "a", HostID: "h", Status: "online"}}, sessions)
	server := httptest.NewServer(manager)
	defer server.Close()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "?agentId=a&hostId=h"
	bad, response, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Authorization": []string{"Agent invalid"}})
	if bad != nil {
		_ = bad.Close()
	}
	if err == nil || response == nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized dial err=%v response=%v", err, response)
	}
	ws, _, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Authorization": []string{"Agent credential"}})
	if err != nil {
		t.Fatalf("authorized dial: %v", err)
	}
	if !manager.Online("a") {
		t.Fatal("authenticated peer should be online")
	}
	channel, err := manager.Open(agentsession.Session{ID: "session-1", UserID: "operator", HostID: "h", AgentID: "a", Purpose: agentsession.PowerShell})
	if err != nil {
		t.Fatalf("open purpose-bound channel: %v", err)
	}
	var open protocol.TunnelFrame
	_ = ws.SetReadDeadline(time.Now().Add(time.Second))
	if err = ws.ReadJSON(&open); err != nil || open.Type != "open" || open.Purpose != "powershell" {
		t.Fatalf("open=%#v err=%v", open, err)
	}
	if err = ws.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: "session-1", Payload: MarshalPayload("Get-Date")}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if inbound, err := channel.Receive(ctx); err != nil || inbound.Type != "data" {
		t.Fatalf("inbound=%#v err=%v", inbound, err)
	}
	if err = ws.WriteJSON(map[string]string{"type": "ping"}); err != nil {
		t.Fatal(err)
	}
	var pong struct {
		Type string `json:"type"`
	}
	_ = ws.SetReadDeadline(time.Now().Add(time.Second))
	if err = ws.ReadJSON(&pong); err != nil || pong.Type != "pong" {
		t.Fatalf("pong=%#v err=%v", pong, err)
	}
	_ = ws.Close()
	deadline := time.Now().Add(time.Second)
	for manager.Online("a") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if manager.Online("a") || sessions.closed != "a" {
		t.Fatalf("disconnect cleanup online=%t closed=%q", manager.Online("a"), sessions.closed)
	}
}

func TestTunnelJSONHeartbeatRefreshesReadDeadline(t *testing.T) {
	manager := New(testAgents{record: agent.Record{AgentID: "a", HostID: "h", Status: "online"}}, &testSessions{})
	server := httptest.NewServer(manager)
	defer server.Close()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "?agentId=a&hostId=h"
	ws, _, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Authorization": []string{"Agent credential"}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	var peer *peer
	deadline := time.Now().Add(time.Second)
	for peer == nil && time.Now().Before(deadline) {
		manager.mu.RLock()
		peer = manager.peers["a"]
		manager.mu.RUnlock()
		time.Sleep(time.Millisecond)
	}
	if peer == nil {
		t.Fatal("peer is not online")
	}
	_ = peer.ws.SetReadDeadline(time.Now().Add(40 * time.Millisecond))
	for range 5 {
		if err = ws.WriteJSON(protocol.TunnelFrame{Type: "ping"}); err != nil {
			t.Fatal(err)
		}
		var pong protocol.TunnelFrame
		_ = ws.SetReadDeadline(time.Now().Add(time.Second))
		if err = ws.ReadJSON(&pong); err != nil || pong.Type != "pong" {
			t.Fatalf("pong=%#v err=%v", pong, err)
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !manager.Online("a") {
		t.Fatal("valid JSON heartbeats must keep the Agent tunnel online")
	}
}
