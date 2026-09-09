//go:build integration

package agenttunnel

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/gorilla/websocket"
)

// TestWebSocketLongDisconnectMatrix keeps Agent and Terminal channels open
// across repeated, bounded network outages. The test records cleanup and
// reconnect evidence instead of treating a successful dial as sufficient.
func TestWebSocketLongDisconnectMatrix(t *testing.T) {
	manager := New(stressAgents{}, &testSessions{})
	server := httptest.NewServer(manager)
	defer server.Close()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "?agentId=stress-matrix-1&hostId=stress-matrix-1"
	baseGoroutines := runtime.NumGoroutine()
	start := time.Now()
	reconnects := 0
	for cycle := 0; cycle < 3; cycle++ {
		ws, _, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Authorization": []string{"Agent credential"}})
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(time.Second)
		for !manager.Online("stress-matrix-1") && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if !manager.Online("stress-matrix-1") {
			t.Fatal("agent did not become online")
		}
		for _, purpose := range []agentsession.Purpose{agentsession.Shell, agentsession.Transfer} {
			id := fmt.Sprintf("matrix-%d-%s", cycle, purpose)
			if _, err := manager.Open(agentsession.Session{ID: id, AgentID: "stress-matrix-1", HostID: "stress-matrix-1", UserID: "operator", Purpose: purpose}); err != nil {
				t.Fatal(err)
			}
		}
		// Keep the peer offline long enough to exercise reconnect state and
		// session cleanup, while staying deterministic for the CI gate.
		_ = ws.Close()
		time.Sleep(2 * time.Second)
		deadline = time.Now().Add(2 * time.Second)
		for manager.Online("stress-matrix-1") && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if manager.Online("stress-matrix-1") {
			t.Fatal("peer remained online after disconnect")
		}
		manager.mu.RLock()
		channels := len(manager.channels)
		manager.mu.RUnlock()
		if channels != 0 {
			t.Fatalf("cycle %d leaked channels=%d", cycle, channels)
		}
		reconnects++
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		manager.mu.RLock()
		peers, channels := len(manager.peers), len(manager.channels)
		manager.mu.RUnlock()
		if peers == 0 && channels == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	manager.mu.RLock()
	peers, channels := len(manager.peers), len(manager.channels)
	manager.mu.RUnlock()
	afterGoroutines := runtime.NumGoroutine()
	t.Logf("ws-long-disconnect scenario=agent+terminal cycles=3 outage=2s reconnects=%d duration=%s goroutines_before=%d goroutines_after=%d peers_remaining=%d channels_remaining=%d verdict=%s", reconnects, time.Since(start), baseGoroutines, afterGoroutines, peers, channels, map[bool]string{true: "PASS", false: "FAIL"}[peers == 0 && channels == 0])
	if reconnects != 3 || peers != 0 || channels != 0 {
		t.Fatalf("long disconnect cleanup failed reconnects=%d peers=%d channels=%d", reconnects, peers, channels)
	}
}
