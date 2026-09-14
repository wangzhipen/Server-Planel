package agentclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestRegisteredConfigRequiresHTTPAndCredential(t *testing.T) {
	for _, test := range []struct {
		name   string
		config Config
		valid  bool
	}{
		{"complete HTTP", Config{PanelURL: "http://panel.example", AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "0.1"}, true},
		{"complete HTTPS", Config{PanelURL: "https://panel.example", AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "0.1"}, true},
		{"missing credential", Config{PanelURL: "http://panel.example", AgentID: "agent", HostID: "host", AgentVersion: "0.1"}, false},
		{"invalid relay", Config{PanelURL: "http://panel.example", AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "0.1", RelayEndpoints: []string{"http://relay.example"}}, false},
		{"proxy and relay", Config{PanelURL: "http://panel.example", AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "0.1", RelayEndpoints: []string{"https://relay.example"}, ProxyURL: "https://proxy.example", NoProxy: []string{"localhost"}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := test.config.ValidateRegistered(); (err == nil) != test.valid {
				t.Fatalf("ValidateRegistered() = %v", err)
			}
		})
	}
}

func TestTunnelURLMatchesPanelTransport(t *testing.T) {
	base := Config{AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "0.1"}
	for _, test := range []struct {
		panel, want string
	}{
		{"http://panel.example/base", "ws://panel.example/base/agent/v8/tunnel?agentId=agent&hostId=host"},
		{"https://panel.example/base", "wss://panel.example/base/agent/v8/tunnel?agentId=agent&hostId=host"},
	} {
		base.PanelURL = test.panel
		got, err := tunnelURL(base)
		if err != nil || got != test.want {
			t.Fatalf("tunnelURL(%q) = %q, %v", test.panel, got, err)
		}
	}
}

func TestInventoryUsesAuthenticatedAgentRequestResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/agent/v8/inventory" || request.Header.Get("Authorization") != "Agent credential" || request.Header.Get("X-V8-Agent-ID") != "agent" {
			t.Fatalf("request path=%s authorization=%q agent-id=%q", request.URL.Path, request.Header.Get("Authorization"), request.Header.Get("X-V8-Agent-ID"))
		}
		var payload protocol.InventoryRequest
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil || len(payload.Inventory) != 1 || payload.Inventory[0].Key != "hostname" {
			t.Fatalf("inventory payload=%#v err=%v", payload, err)
		}
		_ = json.NewEncoder(writer).Encode(protocol.InventoryResponse{Success: true, Accepted: 1})
	}))
	defer server.Close()
	err := Inventory(context.Background(), server.Client(), Config{PanelURL: server.URL, AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "v5"}, []protocol.InventoryItem{{Category: "system", Key: "hostname", Value: "linux"}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRefreshRelayCredentialUsesPanelAgentCredential(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/agent/v8/relay-credential" || request.Header.Get("Authorization") != "Agent credential" || request.Header.Get("X-V8-Agent-ID") != "agent" {
			t.Fatalf("request path=%s authorization=%q agent-id=%q", request.URL.Path, request.Header.Get("Authorization"), request.Header.Get("X-V8-Agent-ID"))
		}
		var payload protocol.HeartbeatRequest
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil || payload.AgentID != "agent" || payload.HostID != "host" {
			t.Fatalf("payload=%#v err=%v", payload, err)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "relayCredential": "relay-secret"})
	}))
	defer server.Close()
	credential, err := RefreshRelayCredential(context.Background(), server.Client(), Config{PanelURL: server.URL, AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "v8"}, protocol.Identity{MachineID: "machine"})
	if err != nil || credential != "relay-secret" {
		t.Fatalf("credential=%q err=%v", credential, err)
	}
}
