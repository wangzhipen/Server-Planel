package agentclient

import "testing"

func TestRegisteredConfigRequiresHTTPAndCredential(t *testing.T) {
	for _, test := range []struct {
		name   string
		config Config
		valid  bool
	}{
		{"complete HTTP", Config{PanelURL: "http://panel.example", AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "0.1"}, true},
		{"complete HTTPS", Config{PanelURL: "https://panel.example", AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "0.1"}, true},
		{"missing credential", Config{PanelURL: "http://panel.example", AgentID: "agent", HostID: "host", AgentVersion: "0.1"}, false},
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
		{"http://panel.example/base", "ws://panel.example/base/agent/v4/tunnel?agentId=agent&hostId=host"},
		{"https://panel.example/base", "wss://panel.example/base/agent/v4/tunnel?agentId=agent&hostId=host"},
	} {
		base.PanelURL = test.panel
		got, err := tunnelURL(base)
		if err != nil || got != test.want {
			t.Fatalf("tunnelURL(%q) = %q, %v", test.panel, got, err)
		}
	}
}
