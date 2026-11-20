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
	"github.com/gorilla/websocket"
)

// The panel acknowledges shell output only for an Agent that offered flow
// control in its "opened" frame (T-01); older Agents reject "ack" frames.
func TestChannelAcknowledgesOutputOnlyWhenTheAgentOffersFlow(t *testing.T) {
	for _, offered := range []bool{true, false} {
		manager := New(testAgents{record: agent.Record{AgentID: "a", HostID: "h", Status: "online"}}, &testSessions{})
		server := httptest.NewServer(manager)
		endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "?agentId=a&hostId=h"
		ws, _, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Authorization": []string{"Agent credential"}})
		if err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(time.Second); !manager.Online("a") && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		channel, err := manager.Open(agentsession.Session{ID: "s", UserID: "u", HostID: "h", AgentID: "a", Purpose: agentsession.Shell})
		if err != nil {
			t.Fatal(err)
		}
		var frame protocol.TunnelFrame
		_ = ws.SetReadDeadline(time.Now().Add(time.Second))
		if err := ws.ReadJSON(&frame); err != nil || frame.Type != "open" {
			t.Fatalf("open=%#v err=%v", frame, err)
		}
		opened := protocol.TunnelFrame{Type: "opened", SessionID: "s"}
		if offered {
			opened.Payload = json.RawMessage(`{"flow":131072}`)
		}
		_ = ws.WriteJSON(opened)
		_ = ws.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: "s", Sequence: 5, Payload: MarshalPayload("hello")})
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		for i := 0; i < 2; i++ {
			if _, err := channel.Receive(ctx); err != nil {
				t.Fatal(err)
			}
		}
		cancel()
		var acks []uint64
		for {
			_ = ws.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			if ws.ReadJSON(&frame) != nil {
				break
			}
			if frame.Type == "ack" {
				acks = append(acks, frame.Sequence)
			}
		}
		if offered && (len(acks) != 2 || acks[0] != 0 || acks[1] != 5) {
			t.Fatalf("offered: acks=%v, want [0 5]", acks)
		}
		if !offered && len(acks) != 0 {
			t.Fatalf("not offered: acks=%v, want none", acks)
		}
		_ = ws.Close()
		server.Close()
	}
}
