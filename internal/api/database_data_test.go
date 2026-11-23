package api

import (
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDatabaseDataRequiresAdminConfirmationAndTypedValues(t *testing.T) {
	for _, tc := range []struct {
		role, action, body string
		status, calls      int
	}{
		{"member", "update", `{"engine":"mysql","credentialId":"db-mysql-host-1","database":"app","table":"items","confirm":true}`, 403, 0},
		{"admin", "insert", `{"engine":"mysql","credentialId":"db-mysql-host-1","database":"app","table":"items","values":{"id":"1"}}`, 400, 0},
		{"admin", "query", `{"engine":"mysql","credentialId":"db-mysql-host-1","database":"app","table":"items","filters":{"id":123}}`, 400, 0},
		{"readonly", "query", `{"engine":"mysql","credentialId":"db-mysql-host-1","database":"app","table":"items","filters":{"id":"9007199254740993"}}`, 403, 0},
		{"readonly", "query", `{"engine":"mysql","credentialId":"db-mysql-owned","database":"app","table":"items","filters":{"id":"9007199254740993"}}`, 200, 1},
		{"admin", "insert", `{"engine":"mysql","credentialId":"db-mysql-host-1","database":"mysql","table":"user","values":{"id":"1"},"confirm":true}`, 400, 0},
		{"admin", "arbitrary_sql", `{}`, 404, 0},
	} {
		t.Run(tc.role+tc.action+tc.body, func(t *testing.T) {
			service := &databaseProbeService{result: protocol.DatabaseResponse{Success: true}}
			engine, resolver := databaseProbeRouter(t, service, tc.role)
			if _, err := resolver.Store("db-mysql-host-1", "root", "fixture-secret", ""); err != nil {
				t.Fatal(err)
			}
			if _, err := resolver.StoreOwned("user-1", "db-mysql-owned", "viewer", "viewer-secret", ""); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v8/hosts/host-1/database/data/"+tc.action, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			if rec.Code != tc.status || service.calls != tc.calls {
				t.Fatalf("status=%d calls=%d body=%s", rec.Code, service.calls, rec.Body.String())
			}
		})
	}
}
