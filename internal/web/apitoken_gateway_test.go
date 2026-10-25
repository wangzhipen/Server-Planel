package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/apitoken"
)

type tokenSettings struct {
	mu     sync.Mutex
	values map[string]string
}

func (m *tokenSettings) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}

func (m *tokenSettings) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, value := range values {
		m.values[key] = value
	}
	return nil
}

func TestAPITokensAuthenticateAsTheirOwner(t *testing.T) {
	services := NewTestServices()
	services.APITokens = &apitoken.Service{Store: &tokenSettings{values: map[string]string{}}}
	server := NewServer(services)
	ctx := context.Background()
	_, readOnly, err := services.APITokens.Create(ctx, "admin-1", "admin", "monitoring", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, readWrite, err := services.APITokens.Create(ctx, "admin-1", "admin", "automation", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		record := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		server.ServeHTTP(record, request)
		return record
	}
	if record := call(http.MethodGet, "/api/v8/hosts", readOnly, ""); record.Code != http.StatusOK || !strings.Contains(record.Body.String(), "host-1") {
		t.Fatalf("read with token: %d %s", record.Code, record.Body.String())
	}
	if record := call(http.MethodPost, "/api/v8/account/api-tokens", readOnly, `{"name":"x"}`); record.Code != http.StatusUnauthorized {
		t.Fatalf("read-only token wrote: %d %s", record.Code, record.Body.String())
	}
	if record := call(http.MethodPost, "/api/v8/account/api-tokens", readWrite, `{"name":"x"}`); record.Code != http.StatusForbidden {
		t.Fatalf("token minted a token: %d %s", record.Code, record.Body.String())
	}
	if record := call(http.MethodGet, "/api/v8/hosts", "spk_not-a-token", ""); record.Code != http.StatusUnauthorized {
		t.Fatalf("unknown token: %d", record.Code)
	}
}
