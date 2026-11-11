package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
	"github.com/gin-gonic/gin"
)

// Transfers are open to any signed-in account; the handler alone keeps one
// user out of another's transfers and out of hosts they hold no grant on.
func TestTransfersStayWithTheirOwnerAndGrantedHosts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "h1", Enabled: true}, hosts.Host{ID: "h2", Enabled: true})
	access := hosts.NewAccessResolver(repository, map[string][]string{"member-1": {"h1"}, "member-2": {"h1"}, "viewer-1": {"h1"}})
	transfers := transfer.New(transfer.AuthorizerFunc(func(context.Context, string, string, string) error { return nil }))
	handler := NewWorkflowHandler(nil, transfers, nil, nil, access, nil, nil)
	router := func(id, role string) *gin.Engine {
		engine := gin.New()
		engine.Use(func(c *gin.Context) { c.Set("server.panel.principal", server.Principal{ID: id, Role: role}); c.Next() })
		group := engine.Group("/api/v8")
		group.POST("/transfers", handler.CreateTransfer)
		group.GET("/transfers/:transferId", handler.GetTransfer)
		group.POST("/transfers/:transferId/start", handler.StartTransfer)
		group.POST("/transfers/:transferId/cancel", handler.CancelTransfer)
		return engine
	}
	call := func(engine *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		return response
	}
	body := func(source, destination string) string {
		return `{"sourceType":"host","sourceHostId":"` + source + `","sourcePath":"/srv/a.txt","destinationType":"host","destinationHostId":"` + destination + `","destinationPath":"/srv/b.txt","size":1}`
	}
	member := router("member-1", "member")

	if response := call(member, http.MethodPost, "/api/v8/transfers", body("h1", "h2")); response.Code != http.StatusForbidden {
		t.Fatalf("transfer to a host without a grant: %d %s", response.Code, response.Body.String())
	}
	if response := call(member, http.MethodPost, "/api/v8/transfers", body("h2", "h1")); response.Code != http.StatusForbidden {
		t.Fatalf("transfer from a host without a grant: %d %s", response.Code, response.Body.String())
	}
	if response := call(router("viewer-1", "readonly"), http.MethodPost, "/api/v8/transfers", body("h1", "h1")); response.Code != http.StatusForbidden {
		t.Fatalf("a read-only account wrote to a host: %d %s", response.Code, response.Body.String())
	}
	created := call(member, http.MethodPost, "/api/v8/transfers", body("h1", "h1"))
	if created.Code != http.StatusCreated {
		t.Fatalf("own transfer: %d %s", created.Code, created.Body.String())
	}
	var result struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil || result.Task.ID == "" {
		t.Fatalf("created: %s", created.Body.String())
	}
	id := result.Task.ID

	other := router("member-2", "member")
	for _, attempt := range []struct{ method, path string }{
		{http.MethodGet, "/api/v8/transfers/" + id},
		{http.MethodPost, "/api/v8/transfers/" + id + "/start"},
		{http.MethodPost, "/api/v8/transfers/" + id + "/cancel"},
	} {
		if response := call(other, attempt.method, attempt.path, ""); response.Code != http.StatusNotFound {
			t.Fatalf("another user's %s %s: %d %s", attempt.method, attempt.path, response.Code, response.Body.String())
		}
	}
	if task, _ := transfers.Get(context.Background(), id); task.Status != transfer.Queued {
		t.Fatalf("another user changed the transfer: %s", task.Status)
	}
	if response := call(member, http.MethodGet, "/api/v8/transfers/"+id, ""); response.Code != http.StatusOK {
		t.Fatalf("owner read: %d %s", response.Code, response.Body.String())
	}
}
