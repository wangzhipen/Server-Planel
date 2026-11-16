package api

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aieval"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// Evaluations are for administrators only; an unknown run is a 404, a
// provider that does not exist is refused, and a panel without the runner
// says the feature is unavailable.
func TestEvalRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	service := core.NewService(db, core.Config{ProviderID: "test", BaseURL: "http://127.0.0.1:1", Model: "m", APIKey: "k", AllowHTTP: true, AllowPrivate: true})
	runner := &aieval.Runner{AI: service, DB: db}
	if err := runner.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	serve := func(role string, handler *AIExtraHandler, method, path, body string) *httptest.ResponseRecorder {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "u1", Role: role})
			c.Next()
		})
		RegisterAIExtraRoutes(group, handler)
		record := httptest.NewRecorder()
		engine.ServeHTTP(record, httptest.NewRequest(method, path, strings.NewReader(body)))
		return record
	}
	handler := &AIExtraHandler{Core: service, Evals: runner}
	if record := serve(hosts.RoleMember, handler, http.MethodGet, "/api/v8/ai/evals", ""); record.Code != http.StatusForbidden {
		t.Fatalf("member list: %d", record.Code)
	}
	if record := serve(hosts.RoleMember, handler, http.MethodPost, "/api/v8/ai/evals", `{}`); record.Code != http.StatusForbidden {
		t.Fatalf("member start: %d", record.Code)
	}
	ops, _ := aieval.Scenarios("ops")
	record := serve("admin", handler, http.MethodGet, "/api/v8/ai/evals", "")
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"runs":[]`) || !strings.Contains(record.Body.String(), fmt.Sprintf(`"tasks":%d}`, len(ops))) {
		t.Fatalf("admin list: %d %s", record.Code, record.Body.String())
	}
	if record := serve("admin", handler, http.MethodGet, "/api/v8/ai/evals/eval_missing", ""); record.Code != http.StatusNotFound {
		t.Fatalf("missing run: %d", record.Code)
	}
	if record := serve("admin", handler, http.MethodPost, "/api/v8/ai/evals", `{"providerId":"nope"}`); record.Code < 400 {
		t.Fatalf("unknown provider: %d %s", record.Code, record.Body.String())
	}
	if record := serve("admin", handler, http.MethodPost, "/api/v8/ai/evals", `not json`); record.Code != http.StatusBadRequest {
		t.Fatalf("bad body: %d", record.Code)
	}
	if record := serve("admin", &AIExtraHandler{Core: service}, http.MethodGet, "/api/v8/ai/evals", ""); record.Code != http.StatusServiceUnavailable {
		t.Fatalf("no runner: %d", record.Code)
	}
}
