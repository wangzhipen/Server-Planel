package remote

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPDesktopGatewayKeepsCredentialOutOfURLAndMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.URL.String() != "/v8/gateway/sessions" {
			t.Fatalf("unexpected gateway URL=%s", r.URL.String())
		}
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			t.Fatalf("authorization header missing")
		}
		var request GatewayRequest
		_ = json.NewDecoder(r.Body).Decode(&request)
		if request.HostID != "host-1" || request.Protocol != "rdp" {
			t.Fatalf("request=%#v", request)
		}
		_ = json.NewEncoder(w).Encode(GatewaySession{ID: "session-1", Protocol: "rdp", Status: "connecting"})
	}))
	defer server.Close()
	gateway := &HTTPDesktopGateway{BaseURL: server.URL, Token: "secret-token", AllowInsecureTest: true}
	session, err := gateway.Open(t.Context(), GatewayRequest{HostID: "host-1", Protocol: "rdp"})
	if err != nil {
		t.Fatal(err)
	}
	if session.ID != "session-1" || strings.Contains(session.ID, "secret") {
		t.Fatalf("session=%#v", session)
	}
}
