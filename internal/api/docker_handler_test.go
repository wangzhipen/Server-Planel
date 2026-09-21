package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/service/docker"
	"github.com/gin-gonic/gin"
)

type dockerHandlerController struct{}

func (dockerHandlerController) ValidateRequest(protocol.DockerRequest) error { return nil }
func (dockerHandlerController) Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error) {
	return protocol.DockerResponse{Success: true, Output: "ok"}, nil
}
func (dockerHandlerController) Refresh(context.Context, hosts.User, string) (core.Snapshot, error) {
	return core.Snapshot{Host: core.Host{HostID: "host-1", AccessMode: "agent", Status: "running", Running: true}}, nil
}
func (dockerHandlerController) ExecuteWithMode(ctx context.Context, user hosts.User, hostID, _ string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	return dockerHandlerController{}.Execute(ctx, user, hostID, request)
}
func (dockerHandlerController) RefreshWithMode(ctx context.Context, user hosts.User, hostID, _ string) (core.Snapshot, error) {
	return dockerHandlerController{}.Refresh(ctx, user, hostID)
}

type dockerHandlerAccess struct{}

func (dockerHandlerAccess) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "host-1", Enabled: true}, nil
}

func TestDockerHandlerUsesV8ContractShapes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: "member"})
		c.Next()
	})
	RegisterDockerRoutes(group, NewDockerHandler(dockerservice.NewService(dockerHandlerController{}, dockerHandlerAccess{}, nil, nil)))

	record := httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/hosts/host-1/docker", nil))
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"success":true`) {
		t.Fatalf("unexpected Docker V8 response: %d %s", record.Code, record.Body.String())
	}
}
