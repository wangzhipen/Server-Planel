package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func logSearchRouter(t *testing.T, role string) (*gin.Engine, *oplog.Store) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	store := &oplog.Store{DB: db, Dir: filepath.Join(t.TempDir(), "logs")}
	t.Cleanup(func() { store.Close(context.Background()); db.Close() })
	handler := &LogSearchHandler{
		Store:        store,
		CanHost:      func(_ hosts.User, hostID string) bool { return hostID == "mine" },
		VisibleHosts: func(hosts.User) []string { return []string{"mine"} },
		Host: func(_ *gin.Context, hostID string) (string, bool, bool) {
			return map[string]string{"mine": "linux", "other": "linux", "win": "windows"}[hostID], true, hostID != "missing"
		},
	}
	router := gin.New()
	group := router.Group("/api/v8", func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "u1", Username: "u", Role: role})
	})
	RegisterLogSearchRoutes(group, handler)
	return router, store
}

func opsCall(router *gin.Engine, method, path, body string) (int, map[string]any) {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	out := map[string]any{}
	_ = json.Unmarshal(recorder.Body.Bytes(), &out)
	return recorder.Code, out
}

func seedOpsLogs(t *testing.T, store *oplog.Store) {
	t.Helper()
	ctx := context.Background()
	for _, host := range []string{"mine", "other"} {
		if _, err := store.SetSources(ctx, host, []oplog.Source{{Kind: "service", Target: "nginx"}}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.Ingest(ctx, host, nil, []protocol.LogEvent{{Source: "service:nginx", Seq: 1, Severity: "error", Message: "upstream timed out on " + host}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLogSearchKeepsUsersToTheirHosts(t *testing.T) {
	router, store := logSearchRouter(t, "user")
	seedOpsLogs(t, store)
	code, body := opsCall(router, http.MethodGet, "/api/v8/log-search?q=upstream", "")
	lines, _ := body["lines"].([]any)
	if code != http.StatusOK || len(lines) != 1 || !strings.Contains(lines[0].(map[string]any)["message"].(string), "mine") {
		t.Fatalf("search %d %v", code, body)
	}
	if _, body = opsCall(router, http.MethodGet, "/api/v8/log-search?hosts=other", ""); len(body["lines"].([]any)) != 0 {
		t.Fatalf("another host's lines: %v", body)
	}
	id := lines[0].(map[string]any)["id"].(string)
	if code, _ = opsCall(router, http.MethodGet, "/api/v8/log-search/context/"+id, ""); code != http.StatusOK {
		t.Fatalf("context %d", code)
	}
	if code, _ = opsCall(router, http.MethodGet, "/api/v8/hosts/other/log-sources", ""); code != http.StatusNotFound {
		t.Fatalf("other host's sources %d", code)
	}
	if code, _ = opsCall(router, http.MethodPut, "/api/v8/hosts/mine/log-sources", `{"sources":[]}`); code != http.StatusForbidden {
		t.Fatalf("user changed sources %d", code)
	}
	if code, _ = opsCall(router, http.MethodPut, "/api/v8/log-search/settings", `{"retentionDays":7,"capBytes":10737418240}`); code != http.StatusForbidden {
		t.Fatalf("user changed settings %d", code)
	}
	_, body = opsCall(router, http.MethodGet, "/api/v8/log-search?cluster=1", "")
	if clusters, _ := body["clusters"].([]any); len(clusters) != 1 {
		t.Fatalf("clusters %v", body)
	}
}

func TestLogSourcesAreValidatedPerPlatform(t *testing.T) {
	router, _ := logSearchRouter(t, "admin")
	code, body := opsCall(router, http.MethodPut, "/api/v8/hosts/mine/log-sources", `{"sources":[{"kind":"file","target":"/etc/shadow"}]}`)
	if code != http.StatusBadRequest {
		t.Fatalf("shadow accepted %d %v", code, body)
	}
	if code, _ = opsCall(router, http.MethodPut, "/api/v8/hosts/win/log-sources", `{"sources":[{"kind":"service","target":"w3svc"}]}`); code != http.StatusBadRequest {
		t.Fatalf("windows service accepted %d", code)
	}
	code, body = opsCall(router, http.MethodPut, "/api/v8/hosts/mine/log-sources", `{"sources":[{"kind":"service","target":"nginx"},{"kind":"access","target":"/var/log/nginx/access.log"}]}`)
	if sources, _ := body["sources"].([]any); code != http.StatusOK || len(sources) != 2 || body["platform"] != "linux" {
		t.Fatalf("sources %d %v", code, body)
	}
	if code, _ = opsCall(router, http.MethodGet, "/api/v8/hosts/missing/log-sources", ""); code != http.StatusNotFound {
		t.Fatalf("missing host %d", code)
	}
	if code, _ = opsCall(router, http.MethodPut, "/api/v8/log-search/settings", `{"retentionDays":0,"capBytes":10737418240}`); code != http.StatusBadRequest {
		t.Fatalf("zero retention %d", code)
	}
	code, body = opsCall(router, http.MethodPut, "/api/v8/log-search/settings", `{"retentionDays":30,"capBytes":10737418240}`)
	if settings, _ := body["settings"].(map[string]any); code != http.StatusOK || settings["retentionDays"] != float64(30) {
		t.Fatalf("settings %d %v", code, body)
	}
	if code, body = opsCall(router, http.MethodGet, "/api/v8/log-search/attacks?days=3", ""); code != http.StatusOK || body["summary"] == nil {
		t.Fatalf("attacks %d %v", code, body)
	}
}
