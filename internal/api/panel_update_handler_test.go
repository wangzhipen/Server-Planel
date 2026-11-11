package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/updates"
	"github.com/gin-gonic/gin"
)

type updateKV struct {
	mu     sync.Mutex
	values map[string]string
}

func (m *updateKV) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}

func (m *updateKV) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, value := range values {
		m.values[key] = value
	}
	return nil
}

func panelUpdateRouter(t *testing.T, role string, upgrader *updates.Upgrader) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v8", func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "u1", Username: "admin", Role: role})
	})
	RegisterPanelBackupRoutes(group, &PanelBackupHandler{Upgrades: upgrader})
	return router
}

func callUpdate(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestPanelUpdateRoutes(t *testing.T) {
	upgrader := &updates.Upgrader{Settings: &updateKV{values: map[string]string{}}, Dir: t.TempDir(), Base: t.TempDir(), Current: func() string { return "v1.0.0-a-r1" }}

	member := panelUpdateRouter(t, "member", upgrader)
	if got := callUpdate(member, http.MethodGet, "/api/v8/settings/panel-update", ""); got.Code != http.StatusForbidden {
		t.Fatalf("member read: %d", got.Code)
	}
	if got := callUpdate(member, http.MethodPost, "/api/v8/settings/panel-update/upgrade", `{"confirm":"upgrade"}`); got.Code != http.StatusForbidden {
		t.Fatalf("member upgrade: %d", got.Code)
	}

	admin := panelUpdateRouter(t, "admin", upgrader)
	if got := callUpdate(admin, http.MethodGet, "/api/v8/settings/panel-update", ""); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"channel":"stable"`) {
		t.Fatalf("read: %d %s", got.Code, got.Body)
	}
	if got := callUpdate(admin, http.MethodPut, "/api/v8/settings/panel-update", `{"channel":"nightly"}`); got.Code != http.StatusBadRequest {
		t.Fatalf("bad channel: %d", got.Code)
	}
	if got := callUpdate(admin, http.MethodPut, "/api/v8/settings/panel-update", `{"channel":"test","feedUrl":"https://user:pw@example.com"}`); got.Code != http.StatusBadRequest {
		t.Fatalf("credentials in the source: %d", got.Code)
	}
	if got := callUpdate(admin, http.MethodPut, "/api/v8/settings/panel-update", `{"channel":"test","feedUrl":"https://updates.example.com/feed/"}`); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"feedUrl":"https://updates.example.com/feed"`) {
		t.Fatalf("save: %d %s", got.Code, got.Body)
	}
	if got := callUpdate(admin, http.MethodPost, "/api/v8/settings/panel-update/upgrade", `{}`); got.Code != http.StatusBadRequest {
		t.Fatalf("unconfirmed upgrade: %d", got.Code)
	}
	// No upgrade unit installed in Base: refused before anything is fetched.
	if got := callUpdate(admin, http.MethodPost, "/api/v8/settings/panel-update/upgrade", `{"confirm":"upgrade"}`); got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "upgrade unit") {
		t.Fatalf("no unit: %d %s", got.Code, got.Body)
	}

	none := panelUpdateRouter(t, "admin", nil)
	if got := callUpdate(none, http.MethodGet, "/api/v8/settings/panel-update", ""); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("no upgrader: %d", got.Code)
	}
}
