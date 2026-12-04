package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/apitoken"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestAgentSSHRepairRefusesWhatItCannotRepair(t *testing.T) {
	services := NewTestServices()
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "direct-1", Name: "direct", Address: "10.0.0.1", Enabled: true, ConnectionMode: "direct"},
		hosts.Host{ID: "agent-nocred", Name: "agent", Address: "10.0.0.2", Enabled: true, ConnectionMode: "agent"},
		hosts.Host{ID: "agent-win", Name: "win", Address: "10.0.0.3", Enabled: true, ConnectionMode: "agent", OS: "Windows Server 2022", CredentialID: "cred-1"},
		hosts.Host{ID: "agent-cred", Name: "linux", Address: "10.0.0.4", Enabled: true, ConnectionMode: "agent", CredentialID: "cred-1"},
	)
	services.Hosts = hosts.NewAccessResolver(repository, nil)
	services.HostManager = hosts.NewService(repository)
	services.APITokens = &apitoken.Service{Store: &tokenSettings{values: map[string]string{}}}
	server := NewServer(services)
	ctx := context.Background()
	_, admin, err := services.APITokens.Create(ctx, "admin-1", "admin", "ops", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, scoped, err := services.APITokens.Create(ctx, "admin-1", "admin", "scoped", false, 0, apitoken.Scope{Hosts: []string{"agent-cred"}})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, host, token, body string) *httptest.ResponseRecorder {
		record := httptest.NewRecorder()
		request := httptest.NewRequest(method, "/api/v8/hosts/"+host+"/agent/ssh-repair", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		server.ServeHTTP(record, request)
		return record
	}
	cases := []struct {
		host, token, body string
		want              int
	}{
		{"agent-cred", admin, `{"action":"format"}`, http.StatusBadRequest},
		{"direct-1", admin, `{"action":"restart"}`, http.StatusConflict},
		{"agent-nocred", admin, `{"action":"restart"}`, http.StatusConflict},
		{"agent-win", admin, `{"action":"restart"}`, http.StatusBadRequest},
		{"missing", admin, `{"action":"restart"}`, http.StatusNotFound},
		// No host executor in the test services: the request gets as far as running it.
		{"agent-cred", admin, `{"action":"restart"}`, http.StatusServiceUnavailable},
	}
	for _, c := range cases {
		if record := call(http.MethodPost, c.host, c.token, c.body); record.Code != c.want {
			t.Errorf("%s %s: got %d want %d: %s", c.host, c.body, record.Code, c.want, record.Body.String())
		}
	}
	if record := call(http.MethodPost, "agent-cred", scoped, `{"action":"restart"}`); record.Code == http.StatusAccepted || record.Code == http.StatusServiceUnavailable {
		t.Fatalf("scoped token reached the repair: %d", record.Code)
	}
	if record := call(http.MethodGet, "agent-cred", admin, ""); record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"none"`) {
		t.Fatalf("status before any repair: %d %s", record.Code, record.Body.String())
	}
}
