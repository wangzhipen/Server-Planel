package agenttunnel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

type testSessions struct {
	mu     sync.Mutex
	closed string
}

func (t *testSessions) CloseAgent(id string) {
	t.mu.Lock()
	t.closed = id
	t.mu.Unlock()
}

func (t *testSessions) closedAgent() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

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
	onlineDeadline := time.Now().Add(time.Second)
	for !manager.Online("a") && time.Now().Before(onlineDeadline) {
		time.Sleep(time.Millisecond)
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
	closedAgent := sessions.closedAgent()
	if manager.Online("a") || closedAgent != "a" {
		t.Fatalf("disconnect cleanup online=%t closed=%q", manager.Online("a"), closedAgent)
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

func TestDispatchBackpressuresInsteadOfDroppingFrames(t *testing.T) {
	manager := New(testAgents{}, &testSessions{})
	manager.peers["agent-1"] = &peer{agentID: "agent-1", done: make(chan struct{})}
	item := &channel{session: agentsession.Session{ID: "transfer-1", AgentID: "agent-1"}, incoming: make(chan protocol.TunnelFrame, 1), done: make(chan struct{})}
	manager.channels["transfer-1"] = item
	item.incoming <- protocol.TunnelFrame{Type: "data", SessionID: "transfer-1", Sequence: 1}

	done := make(chan bool, 1)
	go func() {
		done <- manager.dispatch("agent-1", protocol.TunnelFrame{Type: "data", SessionID: "transfer-1", Sequence: 2})
	}()
	select {
	case <-done:
		t.Fatal("dispatch returned while the bounded channel was full")
	case <-time.After(20 * time.Millisecond):
	}
	<-item.incoming
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("dispatch rejected a valid frame after backpressure released")
		}
	case <-time.After(time.Second):
		t.Fatal("dispatch did not resume after the relay consumed a frame")
	}
	if frame := <-item.incoming; frame.Sequence != 2 {
		t.Fatalf("sequence = %d, want 2", frame.Sequence)
	}
}

func TestStalePeerRemovalDoesNotCloseReplacementSessions(t *testing.T) {
	manager := New(testAgents{record: agent.Record{AgentID: "a", HostID: "h", Status: "online"}}, &testSessions{})
	server := httptest.NewServer(manager)
	defer server.Close()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "?agentId=a&hostId=h"
	headers := http.Header{"Authorization": []string{"Agent credential"}}
	first, _, err := websocket.DefaultDialer.Dial(endpoint, headers)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	var stale *peer
	deadline := time.Now().Add(time.Second)
	for stale == nil && time.Now().Before(deadline) {
		manager.mu.RLock()
		stale = manager.peers["a"]
		manager.mu.RUnlock()
		if stale == nil {
			time.Sleep(time.Millisecond)
		}
	}
	if stale == nil {
		t.Fatal("first peer did not become active")
	}
	second, _, err := websocket.DefaultDialer.Dial(endpoint, headers)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	deadline = time.Now().Add(time.Second)
	for {
		manager.mu.RLock()
		current := manager.peers["a"]
		manager.mu.RUnlock()
		if current != nil && current != stale {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("replacement peer did not become active")
		}
		time.Sleep(time.Millisecond)
	}
	channel, err := manager.Open(agentsession.Session{ID: "replacement-session", AgentID: "a", HostID: "h", Purpose: agentsession.Transfer})
	if err != nil {
		t.Fatal(err)
	}
	var open protocol.TunnelFrame
	if err = second.ReadJSON(&open); err != nil || open.SessionID != "replacement-session" {
		t.Fatalf("open=%#v err=%v", open, err)
	}
	manager.remove(stale)
	if err = second.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: "replacement-session", Payload: MarshalPayload("ack")}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if frame, receiveErr := channel.Receive(ctx); receiveErr != nil || frame.SessionID != "replacement-session" {
		t.Fatalf("frame=%#v err=%v", frame, receiveErr)
	}
}

func TestTunnelReconnectsAfterAgentRestartWithoutDeadChannel(t *testing.T) {
	sessions := &testSessions{}
	manager := New(testAgents{record: agent.Record{AgentID: "a", HostID: "h", Status: "online"}}, sessions)
	server := httptest.NewServer(manager)
	defer server.Close()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "?agentId=a&hostId=h"

	dial := func() *websocket.Conn {
		ws, _, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Authorization": []string{"Agent credential"}})
		if err != nil {
			t.Fatalf("agent dial: %v", err)
		}
		return ws
	}
	waitOnline := func(want bool) {
		deadline := time.Now().Add(time.Second)
		for manager.Online("a") != want && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if manager.Online("a") != want {
			t.Fatalf("online=%t want %t", manager.Online("a"), want)
		}
	}

	first := dial()
	waitOnline(true)
	_ = first.Close() // simulate agent restart / network drop
	waitOnline(false)

	// Agent reconnects with the same credential; a fresh channel must work.
	second := dial()
	defer second.Close()
	waitOnline(true)
	channel, err := manager.Open(agentsession.Session{ID: "session-2", UserID: "operator", HostID: "h", AgentID: "a", Purpose: agentsession.Shell})
	if err != nil {
		t.Fatalf("open channel after reconnect: %v", err)
	}
	if err := second.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: "session-2", Payload: MarshalPayload("hostname")}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if inbound, err := channel.Receive(ctx); err != nil || inbound.Type != "data" {
		t.Fatalf("inbound after reconnect=%#v err=%v", inbound, err)
	}
}
