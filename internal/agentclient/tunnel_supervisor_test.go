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
	"sync/atomic"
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

func TestTunnelSupervisorRetriesRelayCredentialRefreshAfterPanelRecovery(t *testing.T) {
	var attempts atomic.Int32
	refreshed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/agent/v8/relay-credential" {
			http.NotFound(writer, request)
			return
		}
		if attempts.Add(1) == 1 {
			http.Error(writer, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"success":true,"relayCredential":"refreshed-credential"}`))
		select {
		case <-refreshed:
		default:
			close(refreshed)
		}
	}))
	defer server.Close()

	expired := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"v":1,"exp":%d}`, time.Now().Add(-time.Minute).Unix()))) + ".signature"
	config := Config{
		PanelURL: server.URL, AgentID: "agent-1", HostID: "host-1", Credential: "panel-credential", AgentVersion: "v8",
		RelayEndpoints: []string{"https://127.0.0.1"}, RelayCredential: expired, RelayOnly: true,
		Identity: &protocol.Identity{MachineID: "machine-1"},
	}
	supervisor := NewTunnelSupervisor(config, nil)
	supervisor.Start(context.Background())
	defer supervisor.Stop()
	select {
	case <-refreshed:
		if got := attempts.Load(); got < 2 {
			t.Fatalf("refresh attempts = %d, want at least 2", got)
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("relay credential refresh did not recover after transient 503; attempts = %d", attempts.Load())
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
