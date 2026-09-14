package agentclient

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
)

func jsonPayload(value any) json.RawMessage {
	payload, _ := json.Marshal(value)
	return payload
}

func TestAuthenticationErrorRecognizesStableNetworkCode(t *testing.T) {
	if !isAuthenticationError(&remote.NetworkError{Code: remote.AuthFailed}) {
		t.Fatal("AUTH_FAILED network code must trigger relay credential refresh")
	}
}

func TestRelayCredentialNeedsRefreshNearExpiry(t *testing.T) {
	now := time.Date(2026, 9, 12, 8, 0, 0, 0, time.UTC)
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"v":1,"exp":%d}`, now.Add(30*time.Second).Unix())))
	if !relayCredentialNeedsRefresh(payload+".signature", now) {
		t.Fatal("credential expiring within the refresh window was not selected")
	}
	farPayload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"v":1,"exp":%d}`, now.Add(5*time.Minute).Add(time.Second).Unix())))
	if relayCredentialNeedsRefresh(farPayload+".signature", now) {
		t.Fatal("long-lived credential was refreshed prematurely")
	}
}

func TestTunnelSupervisorRejectsInvalidConfig(t *testing.T) {
	supervisor := NewTunnelSupervisor(Config{}, nil)
	supervisor.Start(context.Background())
	deadline := time.Now().Add(time.Second)
	for supervisor.Status() != TunnelAuthenticationFail && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if supervisor.Status() != TunnelAuthenticationFail {
		t.Fatalf("status = %s, want %s", supervisor.Status(), TunnelAuthenticationFail)
	}
	supervisor.Stop()
}

func TestTunnelDispatchPreservesOpenBeforeFileRequest(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		connection, err := upgrader.Upgrade(writer, request, nil)
		if err != nil {
			return
		}
		defer connection.Close()
		_ = connection.WriteJSON(protocol.TunnelFrame{Type: "open", SessionID: "file-1", Purpose: "file"})
		_ = connection.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: jsonPayload(protocol.FileRequest{Action: "list", Path: "."})})
		<-request.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	order := []string{}
	handler := func(_ context.Context, frame protocol.TunnelFrame, _ func(protocol.TunnelFrame) error) {
		if frame.Type == "open" {
			time.Sleep(50 * time.Millisecond)
		}
		mu.Lock()
		order = append(order, frame.Type)
		count := len(order)
		mu.Unlock()
		if count == 2 {
			cancel()
		}
	}
	config := Config{PanelURL: server.URL, AgentID: "agent-1", HostID: "host-1", Credential: "credential", AgentVersion: "test"}
	_ = runTunnelOnce(ctx, config, handler, nil)
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(order, ",") != "open,data" {
		t.Fatalf("frame order = %v", order)
	}
}
