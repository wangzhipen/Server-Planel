package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agentclient"
)

func TestReEnrollPreservesAgentIdentityAndTransportPolicy(t *testing.T) {
	previousVersion := version
	version = "test-re-enroll"
	t.Cleanup(func() { version = previousVersion })

	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/agent/v8/register" {
			t.Errorf("unexpected registration request: %s %s", request.Method, request.URL.Path)
		}
		var payload struct {
			Envelope struct {
				AgentID string `json:"agentId"`
				HostID  string `json:"hostId"`
			} `json:"envelope"`
			RegistrationToken string `json:"registrationToken"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode registration request: %v", err)
		}
		if payload.Envelope.AgentID != "agent-existing" || payload.Envelope.HostID != "host-existing" || payload.RegistrationToken != "fresh-token" {
			t.Errorf("re-enrollment identity/token mismatch: %+v", payload)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"success":true,"agentId":"agent-existing","hostId":"host-existing","credential":"rotated-panel-credential","relayCredential":"rotated-relay-credential"}`))
	}))
	t.Cleanup(server.Close)

	config := agentclient.Config{
		PanelURL:        server.URL,
		AgentID:         "agent-existing",
		HostID:          "host-existing",
		Credential:      "expired-panel-credential",
		AgentVersion:    "old-version",
		AllowedRoots:    []string{"/tmp/acceptance"},
		RelayEndpoints:  []string{"https://relay.example.test"},
		RelayCredential: "old-relay-credential",
		RelayOnly:       true,
		ProxyURL:        "http://proxy.example.test:8080",
		NoProxy:         []string{"localhost", "127.0.0.1"},
		TrustedCAPEM:    string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})),
	}
	registered, err := reEnrollConfig(context.Background(), config, "fresh-token", "")
	if err != nil {
		t.Fatalf("re-enroll: %v", err)
	}
	if registered.AgentID != config.AgentID || registered.HostID != config.HostID {
		t.Fatalf("stable identity changed: agent=%q host=%q", registered.AgentID, registered.HostID)
	}
	if registered.Credential != "rotated-panel-credential" || registered.RelayCredential != "rotated-relay-credential" {
		t.Fatal("registration credentials were not rotated")
	}
	if registered.AgentVersion != "test-re-enroll" || !registered.RelayOnly || registered.ProxyURL != config.ProxyURL || registered.TrustedCAPEM != config.TrustedCAPEM {
		t.Fatalf("transport policy was not preserved: %+v", registered)
	}
	if len(registered.AllowedRoots) != 1 || registered.AllowedRoots[0] != config.AllowedRoots[0] || len(registered.RelayEndpoints) != 1 || registered.RelayEndpoints[0] != config.RelayEndpoints[0] || len(registered.NoProxy) != len(config.NoProxy) || registered.NoProxy[0] != config.NoProxy[0] || registered.NoProxy[1] != config.NoProxy[1] {
		t.Fatalf("Agent configuration fields were not preserved: %+v", registered)
	}
}

func TestLoadConfigAcceptsUTF8BOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	body := append([]byte{0xef, 0xbb, 0xbf}, []byte(`{"panelUrl":"http://panel.example.test","agentId":"agent-1","hostId":"host-1","credential":"secret","agentVersion":"test"}`)...)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	config, err := loadConfig(path)
	if err != nil {
		t.Fatalf("load BOM-prefixed config: %v", err)
	}
	if config.PanelURL != "http://panel.example.test" || config.AgentID != "agent-1" || config.HostID != "host-1" {
		t.Fatalf("unexpected config: %+v", config)
	}
}

func TestUpdatePanelURLPreservesEnrollmentAndRemovesLegacyTLSFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	body := `{"panelUrl":"https://old-panel.example.test","agentId":"agent-1","hostId":"host-1","credential":"secret","agentVersion":"test","caFile":"old-ca.pem","spkiPin":"old-pin"}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := migratePanelURL(path, "http://panel.example.test"); err != nil {
		t.Fatal(err)
	}
	config, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.PanelURL != "http://panel.example.test" || config.AgentID != "agent-1" || config.HostID != "host-1" || config.Credential != "secret" {
		t.Fatalf("unexpected migrated config: %+v", config)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "caFile") || strings.Contains(string(raw), "spkiPin") {
		t.Fatalf("legacy TLS fields remained in config: %s", raw)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeTokenHandlesWhitespaceCRLFAndBOM(t *testing.T) {
	const want = "tok_en-abc123"
	cases := []string{
		want,                        // plain
		"  " + want + "  ",          // spaces
		want + "\n",                 // LF
		want + "\r\n",               // CRLF
		"\ufeff" + want,             // UTF-8 BOM
		"\ufeff  " + want + " \r\n", // BOM + spaces + CRLF
	}
	for _, in := range cases {
		if got := normalizeToken(in); got != want {
			t.Fatalf("normalizeToken(%q)=%q want %q", in, got, want)
		}
	}
}

type fakeTunnel struct{ status agentclient.TunnelStatus }

func (f fakeTunnel) Status() agentclient.TunnelStatus { return f.status }
func (f fakeTunnel) LastError() string                { return "" }

// A tunnel already up when logging starts is still logged as connected: the
// upgrade waits for that line.
func TestTunnelAlreadyConnectedIsLogged(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	logTunnelStatus(ctx, fakeTunnel{agentclient.TunnelConnected}, agentclient.TunnelDisconnected, 10*time.Millisecond)
	if !strings.Contains(out.String(), "agent tunnel status: connected") {
		t.Fatalf("log %q", out.String())
	}
}
