package api

import (
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	db "github.com/dapenginfo/server-panel-v4/internal/database"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type connectionSettingsMemory map[string]string

func (s connectionSettingsMemory) Get(_ context.Context, key string) (string, bool, error) {
	v, ok := s[key]
	return v, ok, nil
}
func (s connectionSettingsMemory) SetMany(_ context.Context, values map[string]string) error {
	for k, v := range values {
		s[k] = v
	}
	return nil
}
func TestDatabaseConnectionPersistsCustomPortWithoutStoringSecrets(t *testing.T) {
	store := connectionSettingsMemory{}
	service := &databaseProbeService{result: protocol.DatabaseResponse{Success: true}}
	engine, _ := databaseProbeRouter(t, service, "admin", store)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v8/hosts/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}
	body := `{"engine":"mysql","port":13306,"credentialId":"db-mysql-host-1"}`
	if rec := call(http.MethodPut, "host-1/database/connection", body); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	// A second independent HTTP read has no browser-local state.
	if rec := call(http.MethodGet, "host-1/database/connection?engine=mysql", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"port":13306`) {
		t.Fatal(rec.Code, rec.Body.String())
	}
	for _, v := range store {
		if strings.Contains(v, "secret") {
			t.Fatal("connection metadata contains a secret")
		}
	}
	service.err = db.ErrConnection
	if rec := call(http.MethodPut, "host-1/database/connection", strings.Replace(body, "13306", "33306", 1)); rec.Code != 424 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodGet, "host-1/database/connection?engine=mysql", ""); !strings.Contains(rec.Body.String(), `"port":13306`) {
		t.Fatal("failed connection replaced saved metadata")
	}
	if rec := call(http.MethodGet, "host-2/database/connection?engine=mysql", ""); !strings.Contains(rec.Body.String(), `"connection":null`) {
		t.Fatal("host metadata leaked")
	}
	if rec := call(http.MethodGet, "host-1/database/connection?engine=postgresql", ""); !strings.Contains(rec.Body.String(), `"connection":null`) {
		t.Fatal("engine metadata leaked")
	}
	readonly, _ := databaseProbeRouter(t, service, "readonly", store)
	req := httptest.NewRequest(http.MethodPut, "/api/v8/hosts/host-1/database/connection", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	readonly.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatal("readonly saved connection metadata", rec.Code)
	}
}
