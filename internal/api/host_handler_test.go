package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agentmodel "github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
	agentservice "github.com/dapenginfo/server-panel-v4/internal/service/agent"
	hostservice "github.com/dapenginfo/server-panel-v4/internal/service/host"
	"github.com/gin-gonic/gin"
)

type handlerRepository struct{}

func (handlerRepository) List(context.Context, hosts.User) ([]hosts.Host, error) {
	return []hosts.Host{{ID: "host-1", Name: "A", Address: "192.0.2.1", OS: "CentOS 7 x86_64", ConnectionMode: "direct", CredentialID: "must-not-leak", Enabled: true}}, nil
}
func (handlerRepository) Get(context.Context, hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "host-1", Name: "A", Address: "192.0.2.1", OS: "CentOS 7 x86_64", ConnectionMode: "direct", CredentialID: "must-not-leak", Enabled: true}, nil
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

type workspaceAgentAccess struct{}

func (workspaceAgentAccess) AuthorizeHost(_ hosts.User, hostID string) (hosts.Host, error) {
	return hosts.Host{ID: hostID, Name: "workspace", Address: "192.0.2.1", OS: "CentOS 7 x86_64", ConnectionMode: "direct", Enabled: true}, nil
}

type workspaceAgents struct{}

func (workspaceAgents) ByHost(context.Context, string) (agentmodel.Record, error) {
	return agentmodel.Record{}, sql.ErrNoRows
}

type workspaceMonitor struct{}

func (workspaceMonitor) Collect(context.Context, hosts.User, string) (monitoring.Sample, error) {
	return monitoring.Sample{Hostname: "workspace", OS: "CentOS", OSVersion: "7", Kernel: "3.10", Architecture: "x86_64"}, nil
}

func TestHostHandlerWorkspaceReturnsSingleHostContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", v8server.Principal{ID: "admin", Role: "admin"})
		c.Next()
	})
	access := workspaceAgentAccess{}
	agent := agentservice.NewService(access, workspaceAgents{}, nil, agentservice.Options{Monitor: workspaceMonitor{}})
	RegisterHostRoutes(engine.Group("/api/v8"), NewHostHandler(hostservice.NewHostService(handlerRepository{}), agent))
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/hosts/host-1/workspace", nil))
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"platform"`) || !strings.Contains(record.Body.String(), `"packageManager":"yum"`) {
		t.Fatalf("status=%d body=%s", record.Code, record.Body.String())
	}
}

func TestWriteServiceErrorExplainsDirectSSHRecoveryWithoutLeakingDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name    string
		err     error
		status  int
		message string
	}{
		{name: "host key", err: fmt.Errorf("%w: SHA256=private-detail", remote.ErrSSHHostKey), status: http.StatusPreconditionFailed, message: "SSH host key verification failed; verify the target fingerprint and add it to the trusted host-key list"},
		{name: "authentication", err: fmt.Errorf("%w: password=fixture-secret", remote.ErrSSHAuth), status: http.StatusBadGateway, message: "SSH authentication failed; verify the host credential and retry"},
		{name: "credential missing", err: remote.ErrCredentialMissing, status: http.StatusFailedDependency, message: "SSH credential is unavailable; select or recreate the host credential"},
		{name: "timeout", err: remote.ErrTimeout, status: http.StatusGatewayTimeout, message: "SSH connection timed out; verify the target and retry"},
		{name: "connection", err: fmt.Errorf("%w: target detail", remote.ErrSSHConnect), status: http.StatusBadGateway, message: "SSH connection failed; verify the address, port, and firewall"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v8/hosts/host-1/capabilities", nil)
			writeServiceError(ctx, test.err)
			if recorder.Code != test.status || !strings.Contains(recorder.Body.String(), test.message) {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			for _, sensitive := range []string{"private-detail", "password=fixture-secret", "target detail"} {
				if strings.Contains(recorder.Body.String(), sensitive) {
					t.Fatalf("service error leaked %q: %s", sensitive, recorder.Body.String())
				}
			}
		})
	}
}

func TestWriteServiceErrorKeepsUnknownErrorsGeneric(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v8/hosts/host-1/capabilities", nil)
	writeServiceError(ctx, errors.New("unclassified database detail"))
	if recorder.Code != http.StatusInternalServerError || !strings.Contains(recorder.Body.String(), "host service unavailable") || strings.Contains(recorder.Body.String(), "unclassified") {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestWriteHostErrorDirectsVMLabManagedRecordsToVMLab(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodDelete, "/api/v8/hosts/host-vm-11111111-1111-4111-8111-111111111111", nil)
	writeHostError(ctx, hosts.ErrManagedHost)
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "use the VM workspace controls") {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
