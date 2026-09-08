//go:build integration

package agenttunnel

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/gorilla/websocket"
)

type stressAgents struct{}

func (stressAgents) Authenticate(_ context.Context, agentID, credential, hostID string) (agent.Record, error) {
	if credential != "credential" || !strings.HasPrefix(agentID, "stress-") || hostID != agentID {
		return agent.Record{}, agent.ErrUnauthorized
	}
	return agent.Record{AgentID: agentID, HostID: hostID, Status: "online"}, nil
}

// TestWebSocketStressMatrix exercises the production Agent WebSocket handler
// over real TCP sockets. Half of the sessions deliberately stop consuming so
// the bounded per-session queues and disconnect cleanup are observable.
func TestWebSocketStressMatrix(t *testing.T) {
	const (
		peers      = 8
		sessions   = 4
		framesEach = 160
		payloadLen = 4096
	)
	baselineGoroutines := runtime.NumGoroutine()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	manager := New(stressAgents{}, &testSessions{})
	server := httptest.NewServer(manager)
	defer server.Close()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http")
	connections := make([]*websocket.Conn, 0, peers)
	channels := make([]*Channel, 0, peers*sessions)
	var readers sync.WaitGroup
	for peerIndex := 0; peerIndex < peers; peerIndex++ {
		agentID := fmt.Sprintf("stress-%d", peerIndex)
		ws, _, err := websocket.DefaultDialer.Dial(endpoint+"?agentId="+agentID+"&hostId="+agentID, http.Header{"Authorization": []string{"Agent credential"}})
		if err != nil {
			t.Fatalf("peer %s dial: %v", agentID, err)
		}
		connections = append(connections, ws)
		deadline := time.Now().Add(time.Second)
		for !manager.Online(agentID) && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if !manager.Online(agentID) {
			t.Fatalf("peer %s did not become online", agentID)
		}
		// Consume server control frames so write-side backpressure measures the
		// bounded session queues rather than the TCP control channel.
		readers.Add(1)
		go func(conn *websocket.Conn) {
			defer readers.Done()
			for {
				if _, _, readErr := conn.ReadMessage(); readErr != nil {
					return
				}
			}
		}(ws)
		for sessionIndex := 0; sessionIndex < sessions; sessionIndex++ {
			channel, openErr := manager.Open(agentsession.Session{ID: fmt.Sprintf("stress-%d-%d", peerIndex, sessionIndex), AgentID: agentID, HostID: agentID, Purpose: agentsession.Transfer})
			if openErr != nil {
				t.Fatalf("open channel: %v", openErr)
			}
			channels = append(channels, channel)
		}
	}

	payload := strings.Repeat("x", payloadLen)
	var sendWG sync.WaitGroup
	var sendErrors int
	var errorMu sync.Mutex
	for peerIndex, ws := range connections {
		sendWG.Add(1)
		go func(peer int, conn *websocket.Conn) {
			defer sendWG.Done()
			for sequence := 0; sequence < framesEach; sequence++ {
				for sessionIndex := 0; sessionIndex < sessions; sessionIndex++ {
					id := fmt.Sprintf("stress-%d-%d", peer, sessionIndex)
					if err := conn.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: id, Sequence: uint64(sequence), Payload: MarshalPayload(payload)}); err != nil {
						// A slow consumer is expected to observe a bounded write
						// failure once the session disconnects; all other errors are
						// recorded in the matrix.
						if sessionIndex%2 == 1 {
							return
						}
						errorMu.Lock()
						sendErrors++
						errorMu.Unlock()
						return
					}
				}
			}
		}(peerIndex, ws)
	}
	// Drain only the even sessions. Odd sessions remain unread and therefore
	// exercise the bounded queue/backpressure path.
	for index, channel := range channels {
		if index%2 != 0 {
			continue
		}
		go func(ch *Channel) {
			for {
				ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
				_, err := ch.Receive(ctx)
				cancel()
				if err != nil {
					return
				}
			}
		}(channel)
	}
	sendWG.Wait()
	for _, ws := range connections {
		_ = ws.Close()
	}
	readers.Wait()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		manager.mu.RLock()
		remainingPeers, remainingChannels := len(manager.peers), len(manager.channels)
		manager.mu.RUnlock()
		if remainingPeers == 0 && remainingChannels == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	manager.mu.RLock()
	remainingPeers, remainingChannels := len(manager.peers), len(manager.channels)
	manager.mu.RUnlock()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	goroutinesAfter := runtime.NumGoroutine()
	errorMu.Lock()
	errorsSeen := sendErrors
	errorMu.Unlock()
	t.Logf("ws-stress scenario=agent-tunnel peers=%d sessions=%d frames=%d payload=%d duration=%s peak_alloc_bytes=%d goroutines_before=%d goroutines_after=%d errors=%d peers_remaining=%d channels_remaining=%d verdict=%s", peers, peers*sessions, peers*sessions*framesEach, payloadLen, "real-tcp", after.TotalAlloc-before.TotalAlloc, baselineGoroutines, goroutinesAfter, errorsSeen, remainingPeers, remainingChannels, map[bool]string{true: "PASS", false: "FAIL"}[remainingPeers == 0 && remainingChannels == 0])
	if remainingPeers != 0 || remainingChannels != 0 {
		t.Fatalf("WebSocket cleanup leaked peers=%d channels=%d", remainingPeers, remainingChannels)
	}
}
