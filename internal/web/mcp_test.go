package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
)

type webMCPConnector struct{}

func (webMCPConnector) Manifest() mcp.Manifest {
	return mcp.Manifest{ID: "test-host", Name: "Test Host", Version: "1.0.0", Type: mcp.ConnectorHost, Permissions: []string{"host.read"}, Tools: []mcp.ToolDefinition{{Name: "test.host.info", Description: "test", Connector: "test-host", Permission: "host.read", ReadOnly: true, InputSchema: mcp.Schema{Type: "object", Properties: map[string]mcp.SchemaProperty{}}, OutputSchema: mcp.Schema{Type: "object"}}}}
}

func (webMCPConnector) Call(context.Context, mcp.Request) (any, error) {
	return map[string]any{"status": "ok"}, nil
}

func TestMCPContractAndInvokeUseAuthenticatedHostGateway(t *testing.T) {
	services := NewTestServices()
	registry := mcp.NewRegistry(nil)
	if err := registry.Register(webMCPConnector{}); err != nil {
		t.Fatal(err)
	}
	services.MCPRegistry = registry
	services.MCP = mcp.NewGateway(registry, services.Hosts, &webMCPAudit{})
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v8/mcp/contract", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "test.host.info") || !strings.Contains(rec.Body.String(), "contractHash") {
		t.Fatalf("contract status=%d body=%s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v8/mcp/invoke", strings.NewReader(`{"hostId":"host-1","tool":"test.host.info","arguments":{}}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("invoke status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload["success"] != true {
		t.Fatalf("invoke payload=%#v err=%v", payload, err)
	}
}

func TestMCPV8InvokeUsesBodyHostForGatewayAuthorization(t *testing.T) {
	services := NewTestServices()
	registry := mcp.NewRegistry(nil)
	if err := registry.Register(webMCPConnector{}); err != nil {
		t.Fatal(err)
	}
	services.MCPRegistry = registry
	services.MCP = mcp.NewGateway(registry, services.Hosts, &webMCPAudit{})
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v8/mcp/invoke", strings.NewReader(`{"hostId":"host-1","tool":"test.host.info","arguments":{}}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	record := httptest.NewRecorder()
	server.ServeHTTP(record, request)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"success":true`) {
		t.Fatalf("body host authorization status=%d body=%s", record.Code, record.Body.String())
	}
}

type webMCPAudit struct{}

func (*webMCPAudit) Record(context.Context, audit.Event) error { return nil }

func TestMCPRuntimeHealthIncludesContractHash(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "mcpContract") {
		t.Fatalf("health status=%d body=%s", rec.Code, rec.Body.String())
	}
}
