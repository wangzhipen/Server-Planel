package agentclient

import "testing"

func TestRegisteredConfigRequiresHTTPSAndCredential(t *testing.T) {
	for _, test := range []struct {
		name   string
		config Config
		valid  bool
	}{
		{"complete HTTPS", Config{PanelURL: "https://panel.example", AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "0.1"}, true},
		{"plain HTTP", Config{PanelURL: "http://panel.example", AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "0.1"}, false},
		{"missing credential", Config{PanelURL: "https://panel.example", AgentID: "agent", HostID: "host", AgentVersion: "0.1"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := test.config.ValidateRegistered(); (err == nil) != test.valid {
				t.Fatalf("ValidateRegistered() = %v", err)
			}
		})
	}
}
