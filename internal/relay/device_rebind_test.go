package relay

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDeviceRebindRequiresPanelAuthority(t *testing.T) {
	b := newTestBroker(t)
	if err := b.RegisterAgent("old", "deleted", "machine", "old-secret", ""); err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(ServerConfig{Broker: b, PanelCredential: "panel-secret"})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"agentId":"new","hostId":"current","machineId":"machine","previousAgentId":"old","previousHostId":"deleted"}`)
	for _, authorized := range []bool{false, true} {
		request := httptest.NewRequest("POST", "/relay/v8/agent/register", bytes.NewReader(body))
		if authorized {
			request.Header.Set("Authorization", "Bearer panel-secret")
			request.Header.Set("X-V8-Actor", "panel")
			request.Header.Set("X-V8-Audience", "relay-panel")
			request.Header.Set("X-V8-Scope", "tunnel:panel")
		}
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		expected := http.StatusUnauthorized
		if authorized {
			expected = http.StatusOK
		}
		if response.Code != expected {
			t.Fatalf("authorized=%v status=%d", authorized, response.Code)
		}
	}
	if _, err := b.AuthenticateAgent("old", "deleted", "old-secret"); !errors.Is(err, ErrRevoked) {
		t.Fatalf("old device still accepted: %v", err)
	}
}

func TestDeletedDeviceRebindRevokesOldCredentialAndChecksIdentity(t *testing.T) {
	b := newTestBroker(t)
	old, err := b.RegisterAgentWithCredential("old", "deleted", "machine", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.RegisterAgentWithCredential("new", "current", "machine", "", ""); !errors.Is(err, ErrDuplicateIdentity) {
		t.Fatalf("unguarded duplicate: %v", err)
	}
	if _, err = b.RebindDeletedDevice("new", "current", "wrong-machine", "old", "deleted"); err == nil {
		t.Fatal("identity mismatch accepted")
	}
	if _, err = b.AuthenticateAgentWithDevice("old", "deleted", old, "machine"); err != nil {
		t.Fatalf("failed rebind revoked old: %v", err)
	}
	next, err := b.RebindDeletedDevice("new", "current", "machine", "old", "deleted")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.AuthenticateAgentWithDevice("new", "current", next, "machine"); err != nil {
		t.Fatal(err)
	}
	if _, err = b.AuthenticateAgentWithDevice("old", "deleted", old, "machine"); !errors.Is(err, ErrRevoked) {
		t.Fatalf("old credential survived: %v", err)
	}
}
