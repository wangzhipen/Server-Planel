package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	core "github.com/dapenginfo/server-panel-v4/internal/mcp"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	mcpservice "github.com/dapenginfo/server-panel-v4/internal/service/mcp"
	"github.com/gin-gonic/gin"
)

type mcpHandlerRegistry struct{}

func (mcpHandlerRegistry) List(context.Context) []core.ConnectorView { return []core.ConnectorView{} }
func (mcpHandlerRegistry) Tools(context.Context) []core.ToolDefinition {
	return []core.ToolDefinition{{Name: "linux.host.info"}}
}
func (mcpHandlerRegistry) ContractHash() string { return "mcp-test-hash" }
func (mcpHandlerRegistry) Install(context.Context, core.Manifest) (core.ConnectorView, error) {
	return core.ConnectorView{}, nil
}
func (mcpHandlerRegistry) Remove(context.Context, string) error { return nil }
func (mcpHandlerRegistry) SetEnabled(context.Context, string, bool) (core.ConnectorView, error) {
	return core.ConnectorView{}, nil
}
func (mcpHandlerRegistry) Update(context.Context, string, string) (core.ConnectorView, error) {
	return core.ConnectorView{}, nil
}

type mcpHandlerGateway struct{}

func (mcpHandlerGateway) Invoke(context.Context, core.User, string, string, map[string]any) (any, error) {
	return map[string]any{"ok": true}, nil
}

func TestMCPHandlerUsesUnifiedToolService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: "member"})
		c.Next()
	})
	RegisterMCPRoutes(group, NewMCPHandler(mcpservice.NewService(mcpHandlerRegistry{}, mcpHandlerGateway{})))

	contractRecord := httptest.NewRecorder()
	engine.ServeHTTP(contractRecord, httptest.NewRequest(http.MethodGet, "/api/v8/mcp/contract", nil))
	if contractRecord.Code != http.StatusOK || !strings.Contains(contractRecord.Body.String(), "mcp-test-hash") {
		t.Fatalf("unexpected MCP contract response: %d %s", contractRecord.Code, contractRecord.Body.String())
	}

	invokeRecord := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/mcp/invoke", strings.NewReader(`{"hostId":"host-1","tool":"linux.host.info","arguments":{}}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(invokeRecord, request)
	if invokeRecord.Code != http.StatusOK || !strings.Contains(invokeRecord.Body.String(), `"ok":true`) {
		t.Fatalf("unexpected MCP invoke response: %d %s", invokeRecord.Code, invokeRecord.Body.String())
	}
}

func TestMCPHandlerReportsConfirmationBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		err  error
		want string
	}{
		{core.ErrConfirmation, "MCP mutation requires confirmation"},
		{core.ErrStrongConfirmation, "MCP destructive mutation requires strong confirmation"},
	} {
		record := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(record)
		writeMCPServiceError(ctx, test.err)
		if record.Code != http.StatusBadRequest || !strings.Contains(record.Body.String(), test.want) {
			t.Fatalf("err=%v status=%d body=%s", test.err, record.Code, record.Body.String())
		}
	}
}
