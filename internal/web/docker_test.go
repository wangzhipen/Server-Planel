package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestDockerAPIAuthorizesHostBeforeCapabilityLookup(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "member-password", Enabled: true})
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "allowed", Name: "Allowed", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "denied", Name: "Denied", ConnectionMode: "agent", Enabled: true},
	)
	resolver := hosts.NewAccessResolver(repository, map[string][]string{"member": {"allowed"}})
	services := Services{
		Auth:             auth.NewService(users, time.Hour),
		Hosts:            resolver,
		Docker:           dockerservice.NewService(dockerservice.NewMemoryStore()),
		DockerController: &dockerservice.Controller{Hosts: resolver},
	}
	session, _, err := services.Auth.Login(context.Background(), "member", "member-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, hostID := range []string{"denied", "forged-host-id"} {
		request := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/"+hostID+"/docker", nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		NewServer(services).ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("host %s status = %d, want 403", hostID, response.Code)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/allowed/docker", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("authorized host without Agent status = %d, want 503", response.Code)
	}
}

func TestDockerPageDoesNotRenderControlsWithoutLinuxDockerCapability(t *testing.T) {
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/docker?host=host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("Docker page status = %d", response.Code)
	}
	body := response.Body.String()
	if !containsAll(body, "当前主机不是已接入并声明 Docker capability 的 Linux Agent", "Direct/Windows 主机不提供 Docker 管理") {
		t.Fatalf("Docker page exposed management controls without capability: %s", body)
	}
}

func TestDockerTemplateIncludesReadOnlyAIAnalysisEntry(t *testing.T) {
	if !strings.Contains(productionDockerContent, `data-ai-analyze="docker"`) {
		t.Fatal("Docker page is missing the read-only AI anomaly analysis entry")
	}
}

func TestDockerReadOnlyActionsHavePanelRoutes(t *testing.T) {
	for _, action := range []string{"compose_ps", "inspect"} {
		if !dockerReadOnly(action) || dockerTaskMutating(action) {
			t.Fatalf("Docker action %q is not classified as a read-only Panel action", action)
		}
	}
}

func TestDockerComposeAndInspectRequestsReachAuthenticatedReadOnlyPath(t *testing.T) {
	services := NewTestServices()
	services.Hosts = hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "Agent host", ConnectionMode: "agent", OS: "linux", Enabled: true}), nil)
	services.Docker = dockerservice.NewService(dockerservice.NewMemoryStore())
	services.DockerController = &dockerservice.Controller{Hosts: services.Hosts}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v4/hosts/host-1/docker", strings.NewReader(`{"action":"compose_ps","composeFile":"/srv/other/compose.yml"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("compose path status = %d, want 400", response.Code)
	}
	if err := services.Docker.Replace(context.Background(), "host-1", dockerservice.Host{Status: "running", Installed: true, Running: true}, []dockerservice.Container{{ContainerID: "known", Name: "known"}}, nil); err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPost, "/api/v4/hosts/host-1/docker", strings.NewReader(`{"action":"inspect","containerId":"known"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response = httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("inspect read-only path status = %d, want 503 without Agent", response.Code)
	}
}

func containsAll(value string, needles ...string) bool {
	for _, needle := range needles {
		if !strings.Contains(value, needle) {
			return false
		}
	}
	return true
}
