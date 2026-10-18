package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

type directFileAvailability struct{ available bool }

func (d directFileAvailability) Available(string) bool { return d.available }

type capabilityMonitorFunc func(context.Context, hosts.User, string) (monitoring.Sample, error)

func (f capabilityMonitorFunc) Collect(ctx context.Context, actor hosts.User, hostID string) (monitoring.Sample, error) {
	return f(ctx, actor, hostID)
}

type matrixTaskStore struct{ task taskcenter.Task }

func (s *matrixTaskStore) Create(_ context.Context, item taskcenter.Task) (taskcenter.Task, error) {
	s.task = item
	return item, nil
}
func (s *matrixTaskStore) Get(_ context.Context, id string) (taskcenter.Task, error) {
	if s.task.ID != id {
		return taskcenter.Task{}, taskcenter.ErrNotFound
	}
	return s.task, nil
}
func (s *matrixTaskStore) List(_ context.Context, _ taskcenter.Filter) ([]taskcenter.Task, int, error) {
	if s.task.ID == "" {
		return nil, 0, nil
	}
	return []taskcenter.Task{s.task}, 1, nil
}
func (s *matrixTaskStore) Transition(_ context.Context, id string, status taskcenter.Status, message string, now time.Time) (taskcenter.Task, error) {
	if s.task.ID != id {
		return taskcenter.Task{}, taskcenter.ErrNotFound
	}
	s.task.Status, s.task.Message, s.task.UpdatedAt = status, message, now
	return s.task, nil
}
func (s *matrixTaskStore) AddLog(context.Context, string, string, string, time.Time) error {
	return nil
}
func (s *matrixTaskStore) Logs(context.Context, string, int, int) ([]taskcenter.Log, error) {
	return nil, nil
}

func TestV8HostsAPIRequiresAuthAndRetiresOldTransport(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	unauthenticated := httptest.NewRecorder()
	server.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/api/v8/hosts", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("v8 unauthenticated=%d body=%s", unauthenticated.Code, unauthenticated.Body.String())
	}

	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/hosts", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(record, request)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), "host-1") {
		t.Fatalf("v8 hosts status=%d body=%s", record.Code, record.Body.String())
	}
	retired := httptest.NewRecorder()
	server.ServeHTTP(retired, httptest.NewRequest(http.MethodGet, "/api/v4/hosts", nil))
	if retired.Code != http.StatusGone {
		t.Fatalf("retired transport status=%d body=%s", retired.Code, retired.Body.String())
	}
	for _, path := range []string{"/ws/agent", "/ws/v4/terminal", "/ws/v6/terminal", "/ws/v7/terminal", "/ws/legacy/terminal", "/api/legacy/hosts", "/static/js/app.js"} {
		gone := httptest.NewRecorder()
		server.ServeHTTP(gone, httptest.NewRequest(http.MethodGet, path, nil))
		if gone.Code != http.StatusGone {
			t.Fatalf("retired endpoint %s status=%d body=%s", path, gone.Code, gone.Body.String())
		}
	}
}

func TestV8DirectFilesCapabilityUsesConfiguredDirectFileAccess(t *testing.T) {
	services := NewTestServices()
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "direct-host", Name: "Direct host", Address: "192.0.2.10", ConnectionMode: "direct", Enabled: true})
	services.Hosts = hosts.NewAccessResolver(repository, nil)
	services.HostManager = hosts.NewService(repository)
	services.Monitor = capabilityMonitorFunc(func(context.Context, hosts.User, string) (monitoring.Sample, error) {
		return monitoring.Sample{CapturedAt: time.Now()}, nil
	})
	services.DirectFiles = http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	services.DirectFileAccess = directFileAvailability{available: true}
	server := NewServer(services)
	if _, err := server.agentCapabilities.Capabilities(context.Background(), hosts.User{ID: "admin-1", Role: "admin"}, "direct-host"); err != nil {
		t.Fatalf("shared Direct capability service failed: %v", err)
	}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v8/hosts/direct-host/capabilities", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	record := httptest.NewRecorder()
	server.ServeHTTP(record, request)
	if record.Code != http.StatusOK {
		t.Fatalf("direct capabilities status=%d body=%s", record.Code, record.Body.String())
	}
	var response struct {
		CapabilityMatrix []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"capabilityMatrix"`
	}
	if err := json.Unmarshal(record.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	for _, capability := range response.CapabilityMatrix {
		if capability.Name == "files" {
			if capability.Status != "SUPPORTED" {
				t.Fatalf("Direct Files must be advertised when the server-owned root is configured, got %#v", capability)
			}
			return
		}
	}
	t.Fatal("Direct host capability matrix omitted files")
}

func TestV8DirectCapabilityMatrixReflectsConfiguredExecutors(t *testing.T) {
	services := NewTestServices()
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "direct-host", Name: "Direct host", Address: "192.0.2.10", ConnectionMode: "direct", Enabled: true})
	services.Hosts = hosts.NewAccessResolver(repository, nil)
	services.Monitor = capabilityMonitorFunc(func(context.Context, hosts.User, string) (monitoring.Sample, error) {
		return monitoring.Sample{CapturedAt: time.Now()}, nil
	})
	services.Operations = &hostoperations.Service{}
	services.Terminal = http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	services.Software = &software.Service{}
	service := newAgentCapabilitiesService(services)
	result, err := service.Capabilities(context.Background(), hosts.User{ID: "admin-1", Role: "admin"}, "direct-host")
	if err != nil {
		t.Fatalf("direct capability lookup failed: %v", err)
	}
	statuses := make(map[string]string, len(result.CapabilityMatrix))
	for _, capability := range result.CapabilityMatrix {
		statuses[capability.Name] = capability.Status
	}
	for _, name := range []string{"monitoring", "terminal", "software", "services", "processes", "ports", "network", "cron", "websites", "databases"} {
		if statuses[name] != "SUPPORTED" {
			t.Errorf("configured direct %s executor reported %q, want SUPPORTED", name, statuses[name])
		}
	}
	if statuses["docker"] != "REQUIRES_DIRECT_SSH" {
		t.Errorf("unconfigured direct Docker executor reported %q", statuses["docker"])
	}
}

func TestV8HostsAPIDeniesMemberOutsideAssignedHost(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	store.AddUser(auth.User{ID: "member-1", Username: "member-1", Role: "member", Password: "member-password", Enabled: true})
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "演示主机", Address: "192.168.64.125", Enabled: true})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(repository, map[string][]string{}), HostManager: hosts.NewService(repository), StaticDir: filepath.Join("web", "static")}
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "member-1", "member-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/hosts/host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(record, request)
	if record.Code != http.StatusForbidden {
		t.Fatalf("member status=%d body=%s", record.Code, record.Body.String())
	}
}

func TestV8SessionIsAuthorizedByGateway(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/session", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(record, request)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"success":true`) || !strings.Contains(record.Body.String(), `"id":"admin-1"`) {
		t.Fatalf("session status=%d body=%s", record.Code, record.Body.String())
	}
}

func TestV8CrossEntryAuthorizationMatrix(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	store.AddUser(auth.User{ID: "member-a", Username: "member-a", Role: "member", Password: "member-password", Enabled: true})
	store.AddUser(auth.User{ID: "member-b", Username: "member-b", Role: "member", Password: "member-password", Enabled: true})
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "host-a", Name: "A", Address: "192.0.2.10", Enabled: true},
		hosts.Host{ID: "host-b", Name: "B", Address: "192.0.2.11", Enabled: true},
	)
	taskStore := &matrixTaskStore{task: taskcenter.Task{ID: "task-b", UserID: "member-b", Source: taskcenter.SourceOperations, HostID: "host-b", Name: "host-b task", Status: taskcenter.Queued}}
	credentialResolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	adminCredential, err := credentialResolver.Store("admin-global", "root", "", "admin-private-key")
	if err != nil {
		t.Fatal(err)
	}
	otherCredential, err := credentialResolver.StoreOwned("member-b", "member-b-private", "ubuntu", "", "member-b-key")
	if err != nil {
		t.Fatal(err)
	}
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(repository, map[string][]string{"member-a": {"host-a"}, "member-b": {"host-b"}}), HostManager: hosts.NewService(repository), Credentials: credentialResolver, TaskCenter: taskcenter.NewService(taskStore), Terminal: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusSwitchingProtocols) }), DirectFiles: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusSwitchingProtocols) }), StaticDir: filepath.Join("web", "static")}
	server := NewServer(services)
	memberSession, _, err := services.Auth.Login(context.Background(), "member-a", "member-password")
	if err != nil {
		t.Fatal(err)
	}
	adminSession, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, session auth.Session) int {
		record := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		if strings.HasPrefix(path, "/ws/") {
			req.Header.Set("Upgrade", "websocket")
		}
		server.ServeHTTP(record, req)
		return record.Code
	}
	requestBody := func(method, path string, session auth.Session, body string) int {
		record := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		server.ServeHTTP(record, req)
		return record.Code
	}
	for _, item := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v8/diagnostics/sqlite"},
		{http.MethodGet, "/api/v8/audit/retention"},
		{http.MethodPost, "/api/v8/audit/retention/prune"},
	} {
		if code := request(item.method, item.path, memberSession); code != http.StatusForbidden {
			t.Fatalf("member admin route %s %s status=%d", item.method, item.path, code)
		}
	}
	for _, path := range []string{"/api/v8/hosts/host-b", "/api/v8/hosts/host-b/monitor/current", "/api/v8/hosts/host-b/database/backups", "/api/v8/hosts/host-b/database/backups/backup-b/download", "/api/v8/hosts/host-b/desktop/status", "/api/v8/tasks/task-b", "/ws/v8/terminal?hostId=host-b", "/ws/v8/files?hostId=host-b"} {
		if code := request(http.MethodGet, path, memberSession); code != http.StatusForbidden {
			t.Fatalf("member cross-host entry %s status=%d", path, code)
		}
	}
	for _, item := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v8/ai/diagnostics", `{"hostId":"host-b"}`},
		{http.MethodPost, "/api/v8/hosts/host-b/database/test", `{"engine":"mysql","username":"root","password":"fixture-secret"}`},
		{http.MethodPost, "/api/v8/mcp/invoke", `{"hostId":"host-b","tool":"readonly"}`},
	} {
		if code := requestBody(item.method, item.path, memberSession, item.body); code != http.StatusForbidden {
			t.Fatalf("member cross-host body entry %s status=%d", item.path, code)
		}
	}
	if code := requestBody(http.MethodPost, "/api/v8/credentials", memberSession, `{"username":"ubuntu","privateKey":"member-a-key"}`); code != http.StatusCreated {
		t.Fatalf("member personal credential creation status=%d", code)
	}
	memberCredentials, err := credentialResolver.PublicFor("member-a", "member")
	if err != nil || len(memberCredentials) != 1 {
		t.Fatalf("member A credentials=%#v err=%v", memberCredentials, err)
	}
	visibleRecord := httptest.NewRecorder()
	visibleRequest := httptest.NewRequest(http.MethodGet, "/api/v8/credentials", nil)
	visibleRequest.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	server.ServeHTTP(visibleRecord, visibleRequest)
	if visibleRecord.Code != http.StatusOK || strings.Contains(visibleRecord.Body.String(), adminCredential.ID) || strings.Contains(visibleRecord.Body.String(), otherCredential.ID) || !strings.Contains(visibleRecord.Body.String(), memberCredentials[0].ID) {
		t.Fatalf("member credential list did not isolate ownership: %d %s", visibleRecord.Code, visibleRecord.Body.String())
	}
	if code := request(http.MethodDelete, "/api/v8/credentials/"+otherCredential.ID, memberSession); code != http.StatusNotFound {
		t.Fatalf("member cross-owner credential deletion status=%d", code)
	}
	memberBSession, _, err := services.Auth.Login(context.Background(), "member-b", "member-password")
	if err != nil {
		t.Fatal(err)
	}
	if code := request(http.MethodGet, "/api/v8/hosts/host-b", memberBSession); code != http.StatusOK {
		t.Fatalf("assigned host access status=%d", code)
	}
	for _, path := range []string{"/api/v8/ai/providers", "/api/v8/runtime/events"} {
		unauthenticated := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		server.ServeHTTP(unauthenticated, req)
		if unauthenticated.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s status=%d", path, unauthenticated.Code)
		}
	}
	unauthenticatedWS := httptest.NewRecorder()
	unauthWSReq := httptest.NewRequest(http.MethodGet, "/ws/v8/terminal?hostId=host-a", nil)
	unauthWSReq.Header.Set("Upgrade", "websocket")
	server.ServeHTTP(unauthenticatedWS, unauthWSReq)
	if unauthenticatedWS.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated websocket status=%d", unauthenticatedWS.Code)
	}
	if code := request(http.MethodGet, "/api/v8/diagnostics/sqlite", adminSession); code == http.StatusForbidden || code == http.StatusUnauthorized {
		t.Fatalf("admin diagnostics unexpectedly denied status=%d", code)
	}
}

func TestV8ContractRoutesHaveGatewayPolicy(t *testing.T) {
	for _, route := range generated.Routes() {
		path := strings.ReplaceAll(route.Path, "{hostId}", "host-1")
		path = strings.ReplaceAll(path, "{serviceName}", "service")
		path = strings.ReplaceAll(path, "{providerId}", "provider-1")
		path = strings.ReplaceAll(path, "{conversationId}", "conversation-1")
		path = strings.ReplaceAll(path, "{connectorId}", "connector-1")
		path = strings.ReplaceAll(path, "{pluginId}", "plugin-1")
		path = strings.ReplaceAll(path, "{taskId}", "task-1")
		path = strings.ReplaceAll(path, "{kind}", "firewall")
		if permission, ok := v8RoutePermission(path, route.Method); !ok || permission != route.Permission {
			t.Errorf("route %s %s policy=(%q,%v), contract permission=%q", route.Method, route.Path, permission, ok, route.Permission)
		}
	}
}

func TestV8HostCreateUsesBackendGeneratedID(t *testing.T) {
	repository := hosts.NewMemoryRepository()
	services := NewTestServices()
	services.Hosts = hosts.NewAccessResolver(repository, nil)
	services.HostManager = hosts.NewService(repository)
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/hosts", strings.NewReader(`{"name":"Agent","address":"192.0.2.20","connectionMode":"agent"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(record, request)
	if record.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", record.Code, record.Body.String())
	}
	items, err := services.Hosts.AccessibleHosts(hosts.User{ID: "admin", Role: "admin"})
	if err != nil || len(items) != 1 || !strings.HasPrefix(items[0].ID, "host-") {
		t.Fatalf("created hosts=%+v err=%v", items, err)
	}
}

func TestV8HostCreateRejectsDuplicateExplicitID(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "host-dup", Name: "Existing", Address: "192.0.2.20", Enabled: true})
	services := NewTestServices()
	services.Hosts = hosts.NewAccessResolver(repository, nil)
	services.HostManager = hosts.NewService(repository)
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/hosts", strings.NewReader(`{"id":"host-dup","name":"Duplicate","address":"192.0.2.21","connectionMode":"agent"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(record, request)
	if record.Code != http.StatusConflict {
		t.Fatalf("duplicate create status=%d body=%s", record.Code, record.Body.String())
	}
}
