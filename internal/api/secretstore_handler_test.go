package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/secretstore"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type secretStoreSettings map[string]string

func (m secretStoreSettings) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := m[key]
	return value, ok, nil
}

func (m secretStoreSettings) SetMany(_ context.Context, values map[string]string) error {
	for key, value := range values {
		m[key] = value
	}
	return nil
}

func secretStoreEngine(role string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "u1", Role: role})
		c.Next()
	})
	stores := &secretstore.Service{Store: secretStoreSettings{}, Secrets: secretstore.Secrets{
		Seal: func(v string) (string, error) { return "sealed:" + v, nil },
		Open: func(v string) (string, error) { return strings.TrimPrefix(v, "sealed:"), nil },
	}}
	RegisterSecretStoreRoutes(group, &SecretStoreHandler{Stores: stores})
	return engine
}

func TestSecretStoreRoutes(t *testing.T) {
	call := func(engine *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(recorder, request)
		return recorder
	}
	if response := call(secretStoreEngine("member"), http.MethodGet, "/api/v8/secret-stores", ""); response.Code != http.StatusForbidden {
		t.Fatalf("member list: %d", response.Code)
	}
	engine := secretStoreEngine("admin")
	created := call(engine, http.MethodPost, "/api/v8/secret-stores", `{"name":"prod","kind":"vault","address":"https://vault.example.com","authMethod":"token","auth":{"token":"hvs.topsecret"}}`)
	if created.Code != http.StatusOK || strings.Contains(created.Body.String(), "hvs.topsecret") {
		t.Fatalf("create: %d %s", created.Code, created.Body)
	}
	var answer struct {
		Store secretstore.View `json:"store"`
	}
	_ = json.Unmarshal(created.Body.Bytes(), &answer)
	if bad := call(engine, http.MethodPost, "/api/v8/secret-stores", `{"name":"x","kind":"vault","address":"https://v","authMethod":"token"}`); bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "请填写 Vault 令牌") {
		t.Fatalf("missing token: %d %s", bad.Code, bad.Body)
	}
	listed := call(engine, http.MethodGet, "/api/v8/secret-stores", "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"name":"prod"`) || strings.Contains(listed.Body.String(), "hvs.topsecret") || strings.Contains(listed.Body.String(), "sealed") {
		t.Fatalf("list: %d %s", listed.Code, listed.Body)
	}
	if updated := call(engine, http.MethodPut, "/api/v8/secret-stores/"+answer.Store.ID, `{"name":"prod","kind":"vault","address":"https://vault2.example.com","authMethod":"token"}`); updated.Code != http.StatusOK {
		t.Fatalf("update: %d %s", updated.Code, updated.Body)
	}
	if missing := call(engine, http.MethodPost, "/api/v8/secret-stores/nope/test", ""); missing.Code != http.StatusNotFound {
		t.Fatalf("test missing: %d %s", missing.Code, missing.Body)
	}
	if deleted := call(engine, http.MethodDelete, "/api/v8/secret-stores/"+answer.Store.ID, ""); deleted.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", deleted.Code, deleted.Body)
	}
}
