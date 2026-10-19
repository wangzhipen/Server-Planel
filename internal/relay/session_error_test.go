package relay

import (
	"context"
	"crypto/tls"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
)

// A session that goes over its byte budget fails that session only; the
// Agent stays connected and keeps answering heartbeats, so the host does
// not show as unavailable and its other sessions keep working.
func TestRelaySessionErrorKeepsTheAgentConnected(t *testing.T) {
	broker, err := NewBroker(Limits{IdleTimeout: time.Minute, MaxLifetime: time.Hour, MaxBytes: 2048}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = broker.RegisterAgent("agent-1", "host-1", "machine-1", "agent-secret", "primary"); err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(ServerConfig{Broker: broker, PanelCredential: "panel-secret"})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewTLSServer(server)
	defer httpServer.Close()
	dialer := websocket.Dialer{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	agentURL := "wss" + httpServer.URL[len("https"):] + agentTunnelPath + "?agentId=agent-1&hostId=host-1"
	agentWS, response, err := dialer.Dial(agentURL, authHeaders("Agent agent-secret", "agent", "relay-agent", "tunnel:agent"))
	if err != nil {
		t.Fatalf("agent dial status=%v: %v", response, err)
	}
	defer agentWS.Close()
	client, err := agenttunnel.NewRelayClient(agenttunnel.RelayClientConfig{Endpoints: []string{httpServer.URL}, Credential: "panel-secret", TestMode: true, Dialer: &dialer})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Open(context.Background(), agentsession.Session{ID: "session-1", Generation: 1, UserID: "user-1", HostID: "host-1", AgentID: "agent-1", RequestID: "request-1", ChannelType: "vnc", Purpose: agentsession.VNC, Target: "127.0.0.1:5900"}); err != nil {
		t.Fatal(err)
	}
	defer client.Close("session-1")
	var open protocol.TunnelFrame
	_ = agentWS.SetReadDeadline(time.Now().Add(time.Second))
	if err = agentWS.ReadJSON(&open); err != nil || open.Type != "open" {
		t.Fatalf("open=%#v err=%v", open, err)
	}
	big := []byte(`"` + strings.Repeat("x", 4000) + `"`)
	if err := agentWS.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: open.SessionID, Generation: open.Generation, Purpose: open.Purpose, Payload: big}); err != nil {
		t.Fatal(err)
	}
	var reply protocol.TunnelFrame
	_ = agentWS.SetReadDeadline(time.Now().Add(time.Second))
	if err := agentWS.ReadJSON(&reply); err != nil || reply.Type != "error" || reply.SessionID != open.SessionID {
		t.Fatalf("session error = %#v err=%v", reply, err)
	}
	if err := agentWS.WriteJSON(protocol.TunnelFrame{Type: "ping"}); err != nil {
		t.Fatal(err)
	}
	var pong protocol.TunnelFrame
	_ = agentWS.SetReadDeadline(time.Now().Add(time.Second))
	if err := agentWS.ReadJSON(&pong); err != nil || pong.Type != "pong" {
		t.Fatalf("the agent transport was dropped after a session error: %#v err=%v", pong, err)
	}
}
