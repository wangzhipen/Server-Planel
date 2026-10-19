package api

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

type databaseProbeService struct {
	*databaseservice.Service
	request protocol.DatabaseRequest
	actor   hosts.User
	hostID  string
	calls   int
	result  protocol.DatabaseResponse
	err     error
}

func (s *databaseProbeService) Execute(ctx context.Context, actor hosts.User, hostID string, request protocol.DatabaseRequest) (protocol.DatabaseResponse, string, error) {
	s.calls++
	s.request, s.actor, s.hostID = request, actor, hostID
	if _, bounded := ctx.Deadline(); !bounded {
		return protocol.DatabaseResponse{}, "agent", errors.New("probe must have a deadline")
	}
	return s.result, "agent", s.err
}

func databaseProbeRouter(t *testing.T, service databaseService, role string, stores ...settings.Store) (*gin.Engine, *credentials.Resolver) {
	t.Helper()
	resolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Store("db-mysql-host-1", "original-user", "original-secret", ""); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: role})
		c.Next()
	})
	handler := NewDatabaseHandler(nil, resolver, nil, nil)
	handler.service = service
	if len(stores) > 0 {
		handler.WithConnectionStore(stores[0])
	}
	RegisterDatabaseRoutes(group, handler)
	return engine, resolver
}

func TestDatabaseConnectionProbeNeverPersistsOrReturnsCredentials(t *testing.T) {
	for _, outcome := range []struct {
		name   string
		result protocol.DatabaseResponse
		err    error
		status int
	}{
		{"success", protocol.DatabaseResponse{Success: true, Output: "probe-secret raw output"}, nil, http.StatusOK},
		{"executor rejection", protocol.DatabaseResponse{}, errors.New("probe-secret from remote"), http.StatusBadGateway},
		{"unsuccessful response", protocol.DatabaseResponse{Success: false, Output: "probe-secret"}, nil, http.StatusBadGateway},
	} {
		t.Run(outcome.name, func(t *testing.T) {
			service := &databaseProbeService{result: outcome.result, err: outcome.err}
			engine, resolver := databaseProbeRouter(t, service, "admin")
			request := httptest.NewRequest(http.MethodPost, "/api/v8/hosts/host-1/database/test", strings.NewReader(`{"engine":"mysql","port":13306,"username":"candidate","password":"probe-secret"}`))
			request.Header.Set("Content-Type", "application/json")
			record := httptest.NewRecorder()
			engine.ServeHTTP(record, request)
			if record.Code != outcome.status || strings.Contains(record.Body.String(), "probe-secret") || strings.Contains(record.Body.String(), "raw output") {
				t.Fatalf("unsafe probe response: %d %s", record.Code, record.Body.String())
			}
			if service.calls != 1 || service.request.Action != "list_databases" || service.request.Engine != "mysql" || service.request.Port != 13306 || service.request.AdminUsername != "candidate" || service.request.AdminPassword != "probe-secret" || service.request.Confirm || service.hostID != "host-1" || service.actor.ID != "user-1" {
				t.Fatal("probe did not use the authorized read-only executor with request-scoped credentials")
			}
			secret, err := resolver.Resolve("db-mysql-host-1")
			if err != nil || secret.Username != "original-user" || secret.Password != "original-secret" {
				t.Fatal("probe changed an existing credential")
			}
			items, err := resolver.Public()
			if err != nil || len(items) != 1 {
				t.Fatal("probe persisted temporary credentials")
			}
		})
	}
}

func TestDatabaseConnectionProbeRejectsInvalidInputsAndReadOnlyRoles(t *testing.T) {
	for _, item := range []struct {
		name, role, body string
		status           int
	}{
		{"read-only", "readonly", `{"engine":"mysql","username":"root","password":"secret"}`, 403},
		{"unknown role", "unknown", `{"engine":"mysql","username":"root","password":"secret"}`, 403},
		{"bad JSON", "admin", `{`, 400},
		{"unknown engine", "admin", `{"engine":"shell","username":"root","password":"secret"}`, 400},
		{"invalid port", "admin", `{"engine":"mysql","port":65536,"username":"root","password":"secret"}`, 400},
		{"invalid username", "admin", `{"engine":"mysql","username":"root;whoami","password":"secret"}`, 400},
		{"empty password", "admin", `{"engine":"mysql","username":"root","password":""}`, 400},
	} {
		t.Run(item.name, func(t *testing.T) {
			service := &databaseProbeService{result: protocol.DatabaseResponse{Success: true}}
			engine, _ := databaseProbeRouter(t, service, item.role)
			request := httptest.NewRequest(http.MethodPost, "/api/v8/hosts/host-1/database/test", strings.NewReader(item.body))
			request.Header.Set("Content-Type", "application/json")
			record := httptest.NewRecorder()
			engine.ServeHTTP(record, request)
			if record.Code != item.status || service.calls != 0 {
				t.Fatalf("invalid probe reached executor: status=%d calls=%d", record.Code, service.calls)
			}
		})
	}
}

func TestDatabaseConnectionProbePostgresDefaultPortAndMemberAccess(t *testing.T) {
	service := &databaseProbeService{result: protocol.DatabaseResponse{Success: true}}
	engine, _ := databaseProbeRouter(t, service, "member")
	request := httptest.NewRequest(http.MethodPost, "/api/v8/hosts/host-1/database/test", strings.NewReader(`{"engine":"postgresql","username":"postgres","password":"probe-secret"}`))
	request.Header.Set("Content-Type", "application/json")
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, request)
	if record.Code != http.StatusOK || service.request.Port != 5432 || service.request.Engine != "postgresql" || service.actor.Role != "member" {
		t.Fatalf("PostgreSQL probe status=%d port=%d", record.Code, service.request.Port)
	}
}

func TestDatabaseConnectionProbeEnforcesRealHostAuthorization(t *testing.T) {
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", ConnectionMode: "agent", Enabled: true}), nil)
	service := &databaseservice.Service{Hosts: access}
	engine, _ := databaseProbeRouter(t, service, "member")
	request := httptest.NewRequest(http.MethodPost, "/api/v8/hosts/host-1/database/test", strings.NewReader(`{"engine":"mysql","username":"root","password":"probe-secret"}`))
	request.Header.Set("Content-Type", "application/json")
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, request)
	if record.Code != http.StatusForbidden {
		t.Fatalf("unassigned member reached database probe: %d %s", record.Code, record.Body.String())
	}
}
