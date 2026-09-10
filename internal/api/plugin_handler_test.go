package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coremcp "github.com/dapenginfo/server-panel-v4/internal/mcp"
	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	pluginservice "github.com/dapenginfo/server-panel-v4/internal/service/plugin"
	"github.com/gin-gonic/gin"
)

type pluginHandlerMCP struct{}

func (pluginHandlerMCP) Install(context.Context, coremcp.User, coremcp.Manifest) (coremcp.ConnectorView, error) {
	return coremcp.ConnectorView{}, nil
}
func (pluginHandlerMCP) SetEnabled(context.Context, coremcp.User, string, bool) (coremcp.ConnectorView, error) {
	return coremcp.ConnectorView{}, nil
}
func (pluginHandlerMCP) Remove(context.Context, coremcp.User, string) error { return nil }

func TestPluginHandlerUsesContractAndProtectsLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	principal := server.Principal{ID: "member-1", Role: "member"}
	engine.Use(func(c *gin.Context) { c.Set("server.panel.principal", principal); c.Next() })
	registry := pluginregistry.NewService(nil)
	service := pluginservice.NewService(registry, pluginHandlerMCP{}, nil)
	RegisterPluginRoutes(engine.Group("/api/v8"), NewPluginHandler(service))

	list := httptest.NewRecorder()
	engine.ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/v8/plugins", nil))
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "docker") {
		t.Fatalf("plugin list=%d %s", list.Code, list.Body.String())
	}

	state := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPatch, "/api/v8/plugins/docker/state", strings.NewReader(`{"enabled":false}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(state, request)
	if state.Code != http.StatusForbidden {
		t.Fatalf("member state=%d %s", state.Code, state.Body.String())
	}

	principal.Role = "admin"
	install := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/api/v8/plugins", strings.NewReader(`{"manifest":{"name":"Metrics","version":"1.0.0","type":"monitoring","frontend":true,"permissions":["host.read"]}}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(install, request)
	if install.Code != http.StatusCreated || !strings.Contains(install.Body.String(), `"status":"installed"`) {
		t.Fatalf("install=%d %s", install.Code, install.Body.String())
	}
}
