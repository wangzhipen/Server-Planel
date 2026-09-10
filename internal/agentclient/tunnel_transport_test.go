package agentclient

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func TestRelayURLUsesWSSAndHTTPS443Paths(t *testing.T) {
	parsed, err := remote.ValidateRelayEndpoint("wss://relay.example/base")
	if err != nil {
		t.Fatal(err)
	}
	if got := relayURL(parsed, "/relay/v8/agent/tunnel", "wss"); got != "wss://relay.example/base/relay/v8/agent/tunnel" {
		t.Fatalf("ws=%q", got)
	}
	if got := relayURL(parsed, "/relay/v8/agent/stream", "https"); got != "https://relay.example/base/relay/v8/agent/stream" {
		t.Fatalf("http=%q", got)
	}
}

func TestHTTPStreamFallbackCarriesFramesAndReportsConnected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Agent credential" || request.Header.Get("X-V8-Audience") != "relay-agent" {
			t.Fatalf("headers auth=%q audience=%q", request.Header.Get("Authorization"), request.Header.Get("X-V8-Audience"))
		}
		writer.Header().Set("Content-Type", "application/x-ndjson")
		writer.WriteHeader(http.StatusOK)
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
		_ = json.NewEncoder(writer).Encode(protocol.TunnelFrame{Type: "data", SessionID: "s1", Payload: json.RawMessage(`{"ok":true}`)})
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
		// Consume the initial hello so the request body remains a real stream.
		scanner := bufio.NewScanner(request.Body)
		_ = scanner.Scan()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	connected := false
	frames := 0
	err := runTunnelHTTPStream(ctx, Config{PanelURL: server.URL, AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "v8"}, server.URL, func(_ context.Context, frame protocol.TunnelFrame, _ func(protocol.TunnelFrame) error) {
		frames++
		if frame.SessionID == "s1" {
			cancel()
		}
	}, func() { connected = true })
	if !connected || frames != 1 {
		t.Fatalf("connected=%v frames=%d err=%v", connected, frames, err)
	}
}
