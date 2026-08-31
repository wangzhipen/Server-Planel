package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
	hostservice "github.com/dapenginfo/server-panel-v4/internal/service/host"
	"github.com/gin-gonic/gin"
)

type handlerRepository struct{}

func (handlerRepository) List(context.Context, hosts.User) ([]hosts.Host, error) {
	return []hosts.Host{{ID: "host-1", Name: "A", Address: "192.0.2.1", CredentialID: "must-not-leak", Enabled: true}}, nil
}
func (handlerRepository) Get(context.Context, hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "host-1", Name: "A", Address: "192.0.2.1", CredentialID: "must-not-leak", Enabled: true}, nil
}

type handlerWriter struct {
	created hosts.Host
}

func (w *handlerWriter) Create(_ context.Context, host hosts.Host) (hosts.Host, error) {
	host.ID = "host-generated"
	host.Enabled = true
	w.created = host
	return host, nil
}
func (w *handlerWriter) Update(_ context.Context, id string, host hosts.Host) (hosts.Host, error) {
	host.ID = id
	return host, nil
}
func (w *handlerWriter) Delete(context.Context, string) error { return nil }

func TestHostHandlerReturnsContractShapeWithoutCredentialReference(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", v8server.Principal{ID: "admin", Role: "admin"})
		c.Next()
	})
	RegisterHostRoutes(engine.Group("/api/v8"), NewHostHandler(hostservice.NewHostService(handlerRepository{})))
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/hosts", nil))
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"host-1"`) || strings.Contains(record.Body.String(), "must-not-leak") {
		t.Fatalf("status=%d body=%s", record.Code, record.Body.String())
	}
}

func TestHostHandlerCreatesHostWithoutClientSuppliedID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", v8server.Principal{ID: "admin", Role: "admin"})
		c.Next()
	})
	writer := &handlerWriter{}
	RegisterHostRoutes(engine.Group("/api/v8"), NewHostHandler(hostservice.NewHostService(handlerRepository{}, writer)))
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/hosts", strings.NewReader(`{"name":"Agent","address":"192.0.2.2","connectionMode":"agent"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(record, request)
	if record.Code != http.StatusCreated || writer.created.ID != "host-generated" || !strings.Contains(record.Body.String(), `"host-generated"`) {
		t.Fatalf("status=%d body=%s created=%+v", record.Code, record.Body.String(), writer.created)
	}
}

func TestHostHandlerRejectsMemberMutation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", v8server.Principal{ID: "member", Role: "member"})
		c.Next()
	})
	RegisterHostRoutes(engine.Group("/api/v8"), NewHostHandler(hostservice.NewHostService(handlerRepository{}, &handlerWriter{})))
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/hosts", strings.NewReader(`{"name":"Agent","address":"192.0.2.2","connectionMode":"agent"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(record, request)
	if record.Code != http.StatusForbidden {
		t.Fatalf("member mutation status=%d body=%s", record.Code, record.Body.String())
	}
}
