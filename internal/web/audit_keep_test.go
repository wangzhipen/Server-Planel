package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/termrec"
)

func TestAuditKeepHoldsAuditorAndHealth(t *testing.T) {
	t.Setenv("PANEL_CREDENTIAL_ENCRYPTION_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	migrated, err := migration.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	db := migrated.Database()
	services := NewTestServices()
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	store.AddUser(auth.User{ID: "auditor-1", Username: "auditor1", Role: auth.RoleAuditor, Password: "auditor-password-1", Enabled: true})
	services.Auth = auth.NewService(store, time.Hour)
	services.Database = db
	services.Audit = audit.NewService(audit.NewSQLiteStore(db))
	resolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	services.Credentials = resolver
	services.TermRec = &termrec.Store{Dir: filepath.Join(t.TempDir(), "recordings")}
	server := NewServer(services)
	if server.services.AuditHolds == nil || server.services.AuditSeals == nil || server.services.AuditExport == nil || server.services.AuditArchive == nil {
		t.Fatal("audit protection is not wired")
	}
	ctx := context.Background()
	login := func(user, password string) string {
		session, _, err := services.Auth.Login(ctx, user, password)
		if err != nil {
			t.Fatal(err)
		}
		return session.Token
	}
	admin, auditor := login("admin", "correct-password"), login("auditor1", "auditor-password-1")
	call := func(token, method, path string, body any) *httptest.ResponseRecorder {
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		request := httptest.NewRequest(method, path, reader)
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		return response
	}

	// Holds: placed by an administrator, audited, kept from retention.
	from := time.Now().Add(-48 * time.Hour).UTC()
	response := call(admin, http.MethodPost, "/api/v8/audit/holds", map[string]any{"name": "Incident 7", "reason": "police request", "hostIds": []string{"host-1"}, "from": from.Format(time.RFC3339)})
	var created struct {
		Hold struct {
			ID     string `json:"id"`
			Active bool   `json:"active"`
		} `json:"hold"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &created) != nil || !created.Hold.Active {
		t.Fatalf("create hold %d: %s", response.Code, response.Body.String())
	}
	if response = call(admin, http.MethodPost, "/api/v8/audit/holds", map[string]any{"name": "", "from": from.Format(time.RFC3339)}); response.Code != http.StatusBadRequest {
		t.Fatalf("empty hold %d", response.Code)
	}
	set := server.services.AuditHolds.Snapshot(ctx)
	if !set.Covers("host-1", from.Add(time.Hour), from.Add(time.Hour)) {
		t.Fatal("hold does not cover")
	}
	if !server.services.TermRec.Held(termrec.Meta{HostID: "host-1", StartedAt: time.Now()}) {
		t.Fatal("recordings are not held")
	}

	// The auditor reads audit routes and nothing else.
	for _, path := range []string{"/api/v8/audit/holds", "/api/v8/audit/health", "/api/v8/audit/seals", "/api/v8/audit/export", "/api/v8/audit?limit=5", "/api/v8/audit/investigations", "/api/v8/terminal/recordings"} {
		if response = call(auditor, http.MethodGet, path, nil); response.Code != http.StatusOK {
			t.Fatalf("auditor GET %s: %d %s", path, response.Code, response.Body.String())
		}
	}
	for _, item := range []struct{ method, path string }{
		{http.MethodPost, "/api/v8/audit/holds"},
		{http.MethodPost, "/api/v8/audit/holds/" + created.Hold.ID + "/release"},
		{http.MethodPut, "/api/v8/audit/export"},
		{http.MethodPost, "/api/v8/audit/investigations"},
		{http.MethodGet, "/api/v8/users"},
		{http.MethodGet, "/api/v8/settings/security"},
		{http.MethodGet, "/api/v8/hosts/host-1/services"},
	} {
		if response = call(auditor, item.method, item.path, map[string]any{}); response.Code != http.StatusForbidden {
			t.Fatalf("auditor %s %s: %d %s", item.method, item.path, response.Code, response.Body.String())
		}
	}
	// The auditor sees the administrator's operations.
	response = call(auditor, http.MethodGet, "/api/v8/audit?limit=50", nil)
	if !strings.Contains(response.Body.String(), "audit.hold.create") {
		t.Fatalf("auditor does not see admin operations: %s", response.Body.String())
	}

	// Health runs and says what it found.
	response = call(auditor, http.MethodPost, "/api/v8/audit/health", nil)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"retention"`) || !strings.Contains(response.Body.String(), `"holds":1`) {
		t.Fatalf("health %d: %s", response.Code, response.Body.String())
	}
	if response = call(admin, http.MethodGet, "/api/v8/audit/verify", nil); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"health"`) {
		t.Fatalf("verify %d: %s", response.Code, response.Body.String())
	}
	if response = call(admin, http.MethodPost, "/api/v8/audit/seals", nil); response.Code != http.StatusOK {
		t.Fatalf("seal run %d: %s", response.Code, response.Body.String())
	}

	// Export settings keep the webhook secret write-only.
	response = call(admin, http.MethodPut, "/api/v8/audit/export", map[string]any{"syslog": map[string]any{}, "webhook": map[string]any{"url": "https://siem.example.com/hook", "secret": "s3cret"}, "pushEvents": true, "archive": map[string]any{}})
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "s3cret") || !strings.Contains(response.Body.String(), `"hasSecret":true`) {
		t.Fatalf("export settings %d: %s", response.Code, response.Body.String())
	}
	if response = call(admin, http.MethodPut, "/api/v8/audit/export", map[string]any{"syslog": map[string]any{"enabled": true, "address": "no port"}, "webhook": map[string]any{}, "pushEvents": false, "archive": map[string]any{}}); response.Code != http.StatusBadRequest {
		t.Fatalf("bad syslog %d", response.Code)
	}

	// Release: audited.
	if response = call(admin, http.MethodPost, "/api/v8/audit/holds/"+created.Hold.ID+"/release", map[string]any{"note": "closed"}); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"active":false`) {
		t.Fatalf("release %d: %s", response.Code, response.Body.String())
	}
	events, err := server.services.Audit.List(ctx, audit.Filter{Limit: 200, IncludeSystem: true})
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]int{}
	for _, event := range events {
		actions[event.Action]++
	}
	for _, action := range []string{"audit.hold.create", "audit.hold.release", "audit.view", "audit.export.settings"} {
		if actions[action] == 0 {
			t.Fatalf("%s was not audited: %v", action, actions)
		}
	}
	if actions["audit.view"] > 3 {
		t.Fatalf("views are not throttled: %d", actions["audit.view"])
	}
}
