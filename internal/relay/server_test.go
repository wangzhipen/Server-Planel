package relay

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
)

func TestRelayWebSocketBridgesPanelAndAgentWithActorIsolation(t *testing.T) {
	broker, err := NewBroker(Limits{IdleTimeout: time.Minute, MaxLifetime: time.Hour}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}})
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
	channel, err := client.Open(context.Background(), agentsession.Session{ID: "panel-session", UserID: "user-1", HostID: "host-1", AgentID: "agent-1", RequestID: "req-1", ChannelType: "terminal", Purpose: agentsession.Shell})
	if err != nil {
		t.Fatal(err)
	}
	var open protocol.TunnelFrame
	_ = agentWS.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err = agentWS.ReadJSON(&open); err != nil || open.Type != "open" {
		t.Fatalf("agent open=%#v err=%v", open, err)
	}
	if err = channel.Send(protocol.TunnelFrame{Type: "data", SessionID: "panel-session", Payload: json.RawMessage(`{"input":"hostname"}`)}); err != nil {
		t.Fatal(err)
	}
	var inbound protocol.TunnelFrame
	_ = agentWS.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err = agentWS.ReadJSON(&inbound); err != nil || inbound.Type != "data" || inbound.SessionID != open.SessionID {
		t.Fatalf("agent inbound=%#v err=%v", inbound, err)
	}
	if err = agentWS.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: open.SessionID, Payload: json.RawMessage(`{"output":"node"}`)}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := channel.Receive(ctx)
	if err != nil || string(got.Payload) != `{"output":"node"}` || got.SessionID != "panel-session" {
		t.Fatalf("panel inbound=%#v err=%v", got, err)
	}
	if err = channel.Send(protocol.TunnelFrame{Type: "data", SessionID: "other-session", Payload: []byte("no")}); err == nil {
		t.Fatal("channel accepted a foreign session id")
	}
}

func TestRelayMetricsExposeAggregateDesktopSeries(t *testing.T) {
	broker, err := NewBroker(Limits{}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}})
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(ServerConfig{Broker: broker, PanelCredential: "panel-secret"})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	local := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	local.RemoteAddr = "127.0.0.1:9100"
	server.metricsHandler(recorder, local)
	body := recorder.Body.String()
	for _, metric := range []string{
		"v8_relay_desktop_sessions_active",
		"v8_relay_desktop_bytes_rx_total",
		"v8_relay_desktop_bytes_tx_total",
		"v8_relay_desktop_queue_depth",
		"v8_relay_desktop_first_byte_seconds",
		"v8_relay_desktop_session_errors_total",
	} {
		if !strings.Contains(body, metric+" ") {
			t.Fatalf("metrics missing %s: %s", metric, body)
		}
	}
}

func TestRelayQueueMetricsRefreshAfterSessionCleanup(t *testing.T) {
	broker, err := NewBroker(Limits{IdleTimeout: time.Minute, MaxLifetime: time.Hour}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = broker.RegisterAgent("agent-1", "host-1", "machine-1", "agent-secret", "primary"); err != nil {
		t.Fatal(err)
	}
	if _, err = broker.AttachAgent("agent-1", "host-1", "agent-secret"); err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(ServerConfig{Broker: broker, PanelCredential: "panel-secret"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := broker.OpenSession(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "127.0.0.1:5900", hostconnection.TransportRelayWSS)
	if err != nil {
		t.Fatal(err)
	}
	if err = broker.Send(ActorAgent, "agent-1", session.SessionID, []byte(`{"probe":"queued"}`)); err != nil {
		t.Fatal(err)
	}
	server.refreshQueueMetrics()
	if got := server.metrics.queueDepth.Load(); got == 0 {
		t.Fatal("queue gauge did not observe admitted frame")
	}
	if err = broker.Close(ActorPanel, "user-1", session.SessionID); err != nil {
		t.Fatal(err)
	}
	// Cleanup can happen without a final data frame. The gauge must be reset
	// from broker state instead of retaining its previous non-zero sample.
	server.refreshQueueMetrics()
	if got := server.metrics.queueDepth.Load(); got != 0 {
		t.Fatalf("queue gauge retained stale value %d", got)
	}
}

func TestRelayPanelDisconnectClosesOwnedSessions(t *testing.T) {
	broker, err := NewBroker(Limits{IdleTimeout: time.Minute, MaxLifetime: time.Hour}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}})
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
	panelWS, response, err := dialer.Dial("wss"+httpServer.URL[len("https"):]+panelTunnelPath, authHeaders("Bearer panel-secret", "panel", "relay-panel", "tunnel:panel"))
	if err != nil {
		t.Fatalf("panel dial status=%v: %v", response, err)
	}
	payload, _ := json.Marshal(openRequest{UserID: "user-1", HostID: "host-1", AgentID: "agent-1", ChannelType: "vnc", Target: "127.0.0.1:5900", Transport: "relay-wss"})
	if err = panelWS.WriteJSON(protocol.TunnelFrame{Type: "open", RequestID: "disconnect-test", Purpose: "vnc", ChannelType: "vnc", Payload: payload}); err != nil {
		t.Fatal(err)
	}
	_ = panelWS.SetReadDeadline(time.Now().Add(5 * time.Second))
	var opened protocol.TunnelFrame
	if err = panelWS.ReadJSON(&opened); err != nil || opened.Type != "open" {
		t.Fatalf("panel open=%#v err=%v", opened, err)
	}
	// Simulate a browser/tab loss: no protocol close frame is sent.
	_ = panelWS.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(broker.Sessions()) != 0 {
		time.Sleep(25 * time.Millisecond)
	}
	if got := len(broker.Sessions()); got != 0 {
		t.Fatalf("panel disconnect retained %d relay sessions", got)
	}
	if got := broker.QueueDepth(); got != 0 {
		t.Fatalf("panel disconnect retained %d queued frames", got)
	}
}

func TestRelayDesktopCloseForwardsToAgentProvider(t *testing.T) {
	broker, err := NewBroker(Limits{IdleTimeout: time.Minute, MaxLifetime: time.Hour}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}})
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
	if _, err = client.Open(context.Background(), agentsession.Session{ID: "desktop-session", Generation: 7, UserID: "user-1", HostID: "host-1", AgentID: "agent-1", RequestID: "desktop-request", ChannelType: "vnc", Purpose: agentsession.VNC, Target: "127.0.0.1:5900"}); err != nil {
		t.Fatal(err)
	}
	var open protocol.TunnelFrame
	_ = agentWS.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err = agentWS.ReadJSON(&open); err != nil || open.Type != "open" || open.SessionID == "" || open.Generation != 7 {
		t.Fatalf("agent desktop open=%#v err=%v", open, err)
	}
	client.Close("desktop-session")
	var closeFrame protocol.TunnelFrame
	_ = agentWS.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err = agentWS.ReadJSON(&closeFrame); err != nil || closeFrame.Type != "close" || closeFrame.SessionID != open.SessionID || closeFrame.Generation != 7 {
		t.Fatalf("agent desktop close=%#v err=%v", closeFrame, err)
	}
	if got := len(broker.Sessions()); got != 0 {
		t.Fatalf("desktop relay session retained after close: %d", got)
	}
}

func TestRelayIgnoresLateAgentFrameAfterPanelClose(t *testing.T) {
	broker, err := NewBroker(Limits{IdleTimeout: time.Minute, MaxLifetime: time.Hour}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}})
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
	_, err = client.Open(context.Background(), agentsession.Session{ID: "desktop-session-1", Generation: 1, UserID: "user-1", HostID: "host-1", AgentID: "agent-1", RequestID: "desktop-request-1", ChannelType: "vnc", Purpose: agentsession.VNC, Target: "127.0.0.1:5900"})
	if err != nil {
		t.Fatal(err)
	}
	var open protocol.TunnelFrame
	_ = agentWS.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err = agentWS.ReadJSON(&open); err != nil || open.Type != "open" || open.SessionID == "" {
		t.Fatalf("agent first open=%#v err=%v", open, err)
	}
	client.Close("desktop-session-1")
	// Consume the broker-generated close before simulating the provider's late
	// terminal frame. The late frame must be harmless to the Agent transport.
	var closeFrame protocol.TunnelFrame
	_ = agentWS.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err = agentWS.ReadJSON(&closeFrame); err != nil || closeFrame.Type != "close" {
		t.Fatalf("agent close=%#v err=%v", closeFrame, err)
	}
	if err = agentWS.WriteJSON(protocol.TunnelFrame{Type: "closed", SessionID: open.SessionID, Generation: 1, Purpose: string(agentsession.VNC)}); err != nil {
		t.Fatal(err)
	}
	_, err = client.Open(context.Background(), agentsession.Session{ID: "desktop-session-2", Generation: 2, UserID: "user-1", HostID: "host-1", AgentID: "agent-1", RequestID: "desktop-request-2", ChannelType: "vnc", Purpose: agentsession.VNC, Target: "127.0.0.1:5900"})
	if err != nil {
		t.Fatalf("second open after late frame: %v", err)
	}
	defer client.Close("desktop-session-2")
	var secondOpen protocol.TunnelFrame
	_ = agentWS.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err = agentWS.ReadJSON(&secondOpen); err != nil || secondOpen.Type != "open" || secondOpen.SessionID == "" {
		t.Fatalf("agent second open=%#v err=%v", secondOpen, err)
	}
}

func authHeaders(auth, actor, audience, scope string) http.Header {
	return http.Header{"Authorization": []string{auth}, "X-V8-Actor": []string{actor}, "X-V8-Audience": []string{audience}, "X-V8-Scope": []string{scope}}
}
