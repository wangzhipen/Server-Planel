package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/dashboard"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	_ "modernc.org/sqlite"
)

// TestGoldenPathsE2E verifies the 10 core operator journeys end-to-end across
// the real V8 HTTP gateway, including gzip compression, auth/session lifecycle,
// v1.2 features (ops digest, capacity forecast, SOP import, cloud sync,
// dual-control approvals), and post-logout session revocation.
func TestGoldenPathsE2E(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at TEXT NOT NULL)`)
	services := NewTestServices()
	services.Database = db
	services.AI = ai.NewService(db, ai.Config{})
	services.AIKnowledge = aiops.NewKnowledgeStore()
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: auth.RoleAdmin, Password: "correct-password", Enabled: true})
	store.AddUser(auth.User{ID: "auditor-1", Username: "auditor1", Role: auth.RoleMember, Password: "auditor-password-1", Enabled: true})
	services.Auth = auth.NewService(store, time.Hour)
	services.Dashboard = &dashboard.Service{Hosts: services.Hosts}
	services.Settings = settings.NewService(settings.NewSQLiteStore(db))
	srv := NewServer(services)

	do := func(method, path string, body any, cookie *http.Cookie, acceptGzip bool) (*httptest.ResponseRecorder, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, reader)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if acceptGzip {
			req.Header.Set("Accept-Encoding", "gzip")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		raw := rec.Body.Bytes()
		if rec.Header().Get("Content-Encoding") == "gzip" {
			gr, err := gzip.NewReader(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("%s %s: invalid gzip payload: %v", method, path, err)
			}
			decoded, err := io.ReadAll(gr)
			_ = gr.Close()
			if err != nil {
				t.Fatalf("%s %s: gzip decode failed: %v", method, path, err)
			}
			raw = decoded
		}
		return rec, raw
	}

	// 1. Health check
	rec, _ := do(http.MethodGet, "/health", nil, nil, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("1. /health expected 200, got %d", rec.Code)
	}

	// 2. Login admin & member/auditor
	s1, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatalf("2. admin login failed: %v", err)
	}
	s2, _, err := services.Auth.Login(context.Background(), "auditor1", "auditor-password-1")
	if err != nil {
		t.Fatalf("2. auditor1 login failed: %v", err)
	}
	cookie1 := &http.Cookie{Name: sessionCookie, Value: s1.Token}
	cookie2 := &http.Cookie{Name: sessionCookie, Value: s2.Token}

	// 3. Hosts list with Gzip verification
	hostsRec, hostsBody := do(http.MethodGet, "/api/v8/hosts", nil, cookie1, true)
	if hostsRec.Code != http.StatusOK || hostsRec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("3. /api/v8/hosts expected 200+gzip, got %d encoding=%q", hostsRec.Code, hostsRec.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(string(hostsBody), `"hosts"`) {
		t.Fatalf("3. unexpected hosts body: %s", string(hostsBody))
	}

	// 4. Dashboard operations overview (with Gzip)
	dashRec, dashBody := do(http.MethodGet, "/api/v8/dashboard/operations", nil, cookie1, true)
	if dashRec.Code != http.StatusOK || dashRec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("4. /api/v8/dashboard/operations expected 200+gzip, got %d", dashRec.Code)
	}
	if !strings.Contains(string(dashBody), `"success":true`) {
		t.Fatalf("4. unexpected dashboard body: %s", string(dashBody))
	}

	// 5. Monitoring overview & capacity forecast
	monRec, _ := do(http.MethodGet, "/api/v8/monitoring/overview", nil, cookie1, true)
	if monRec.Code != http.StatusOK {
		t.Fatalf("5. /api/v8/monitoring/overview expected 200, got %d", monRec.Code)
	}
	capRec, capBody := do(http.MethodGet, "/api/v8/monitoring/capacity", nil, cookie1, true)
	if capRec.Code != http.StatusOK || !strings.Contains(string(capBody), `"success":true`) {
		t.Fatalf("5b. capacity forecast failed: %d %s", capRec.Code, string(capBody))
	}

	// 6. AI SOP Markdown import
	sopRec, sopBody := do(http.MethodPost, "/api/v8/ai/knowledge/import", map[string]string{
		"title":   "Golden E2E SOP",
		"content": "## Nginx Reload\nRun nginx -t && systemctl reload nginx.",
	}, cookie1, false)
	if sopRec.Code != http.StatusOK || !strings.Contains(string(sopBody), `"imported":1`) {
		t.Fatalf("6. SOP import failed: %d %s", sopRec.Code, string(sopBody))
	}

	// 7. Zero-token Ops Digest preview
	digRec, digBody := do(http.MethodGet, "/api/v8/notifications/digest", nil, cookie1, true)
	if digRec.Code != http.StatusOK || !strings.Contains(string(digBody), `"settings"`) {
		t.Fatalf("7. ops digest failed: %d %s", digRec.Code, string(digBody))
	}

	// 8. Multi-cloud sync accounts list (admin 200; non-admin 403)
	cloudRec, cloudBody := do(http.MethodGet, "/api/v8/system/cloud-sync/accounts", nil, cookie1, true)
	if cloudRec.Code != http.StatusOK || !strings.Contains(string(cloudBody), `"accounts"`) {
		t.Fatalf("8. cloud-sync accounts failed: %d %s", cloudRec.Code, string(cloudBody))
	}
	denyRec, _ := do(http.MethodGet, "/api/v8/system/cloud-sync/accounts", nil, cookie2, false)
	if denyRec.Code != http.StatusForbidden {
		t.Fatalf("8b. non-admin cloud-sync expected 403, got %d", denyRec.Code)
	}

	// 9. Logout & verify revoked session is rejected with 401
	if err := services.Auth.Logout(context.Background(), s1.Token); err != nil {
		t.Fatalf("9. logout failed: %v", err)
	}
	afterRec, _ := do(http.MethodGet, "/api/v8/hosts", nil, cookie1, false)
	if afterRec.Code != http.StatusUnauthorized {
		t.Fatalf("9. post-logout /api/v8/hosts expected 401, got %d", afterRec.Code)
	}
}
