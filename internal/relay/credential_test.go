package relay

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func TestRelayCredentialSurvivesBrokerRestartAndBindsDevice(t *testing.T) {
	key := DeriveCredentialKey("panel-secret")
	now := time.Date(2026, 9, 12, 8, 0, 0, 0, time.UTC)
	newBroker := func() *Broker {
		b, err := NewBrokerWithCredentialKey(Limits{}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}}, key)
		if err != nil {
			t.Fatal(err)
		}
		b.now = func() time.Time { return now }
		return b
	}
	first := newBroker()
	credential, err := first.RegisterAgentWithCredential("agent-1", "host-1", "machine-1", "", "primary")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(credential, ".") {
		t.Fatalf("credential is not signed: %q", credential)
	}
	if _, err = first.AttachAgentWithDevice("agent-1", "host-1", credential, "machine-1"); err != nil {
		t.Fatalf("first attach: %v", err)
	}

	// A fresh broker has no registrations or sessions, matching a Relay
	// process restart. The signed capability reconstructs only its routing
	// identity and does not require a Panel business database lookup.
	restarted := newBroker()
	if _, err = restarted.AuthenticateAgentWithDevice("agent-1", "host-1", credential, "machine-1"); err != nil {
		t.Fatalf("restart authentication: %v", err)
	}
	if generation, err := restarted.AttachAgentWithDevice("agent-1", "host-1", credential, "machine-1"); err != nil || generation != 1 {
		t.Fatalf("restart attach generation=%d err=%v", generation, err)
	}
	if _, err = restarted.AuthenticateAgentWithDevice("agent-1", "host-1", credential, "machine-2"); !errors.Is(err, ErrCredentialRejected) {
		t.Fatalf("wrong device accepted: %v", err)
	}

	claims, err := verifyRelayCredential(key, credential, now, "machine-1")
	if err != nil {
		t.Fatal(err)
	}
	claims.Audience = "panel"
	wrongAudience, err := signRelayCredential(key, claims)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = restarted.AuthenticateAgentWithDevice("agent-1", "host-1", wrongAudience, "machine-1"); !errors.Is(err, ErrCredentialRejected) {
		t.Fatalf("wrong audience accepted: %v", err)
	}
	if _, err = restarted.AuthenticateAgentWithDevice("agent-1", "host-1", credential+"x", "machine-1"); !errors.Is(err, ErrCredentialRejected) {
		t.Fatalf("tampered credential accepted: %v", err)
	}
}

func TestRelayCredentialExpiryClockSkewAndRevoke(t *testing.T) {
	key := DeriveCredentialKey("panel-secret")
	now := time.Date(2026, 9, 12, 8, 0, 0, 0, time.UTC)
	broker, err := NewBrokerWithCredentialKey(Limits{}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	broker.now = func() time.Time { return now }
	credential, err := broker.RegisterAgentWithCredential("agent-1", "host-1", "machine-1", "", "primary")
	if err != nil {
		t.Fatal(err)
	}
	broker.now = func() time.Time { return now.Add(6 * time.Minute) }
	if _, err = broker.AuthenticateAgentWithDevice("agent-1", "host-1", credential, "machine-1"); !errors.Is(err, ErrCredentialExpired) {
		t.Fatalf("expired credential error=%v", err)
	}
	broker.now = func() time.Time { return now }
	if err = broker.RevokeAgent("agent-1", "host-1"); err != nil {
		t.Fatal(err)
	}
	if _, err = broker.AuthenticateAgentWithDevice("agent-1", "host-1", credential, "machine-1"); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked credential error=%v", err)
	}

	future := relayCredentialClaims{Version: relayCredentialVersion, AgentID: "agent-1", HostID: "host-1", MachineID: "machine-1", NodeID: "primary", Audience: "relay-agent", Scope: "tunnel:agent", IssuedAt: now.Add(2 * time.Minute).Unix(), ExpiresAt: now.Add(7 * time.Minute).Unix(), Generation: 1, Nonce: "nonce"}
	futureCredential, err := signRelayCredential(key, future)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = verifyRelayCredential(key, futureCredential, now, "machine-1"); !errors.Is(err, ErrCredentialClockSkew) {
		t.Fatalf("clock skew error=%v", err)
	}
}

func TestRelayRegistrationIssuesRestartStableCredential(t *testing.T) {
	broker, err := NewBroker(Limits{}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}})
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(ServerConfig{Broker: broker, PanelCredential: "panel-secret"})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.NewReader(`{"agentId":"agent-1","hostId":"host-1","machineId":"machine-1"}`)
	request := httptest.NewRequest(http.MethodPost, "/relay/v8/agent/register", body)
	request.Header = authHeaders("Bearer panel-secret", "panel", "relay-panel", "tunnel:panel")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("registration status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Success    bool   `json:"success"`
		Credential string `json:"relayCredential"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || !response.Success {
		t.Fatalf("registration response=%#v err=%v", response, err)
	}
	if _, ok := CredentialExpiry(response.Credential); !ok {
		t.Fatalf("registration returned non-expiring credential: %q", response.Credential)
	}
	metrics := httptest.NewRecorder()
	scrape := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	scrape.RemoteAddr = "127.0.0.1:9100"
	server.metricsHandler(metrics, scrape)
	if !strings.Contains(metrics.Body.String(), "v8_relay_credential_refresh_total 1") {
		t.Fatalf("refresh metric missing: %s", metrics.Body.String())
	}
	if _, err := broker.OpenSession(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "terminal", "", "relay-wss"); !errors.Is(err, ErrRelayUnavailable) {
		// Registration does not mark an Agent online; this guards against
		// accidentally treating credential issuance as a live connection.
		t.Fatalf("registration unexpectedly opened session: %v", err)
	}
}
