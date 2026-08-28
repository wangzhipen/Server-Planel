package web

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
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
	if !containsAll(body, "当前主机没有可用的 Docker Agent 或 Direct SSH 执行方式", "配置已验证 Host Key 的 Linux Direct SSH 主机") {
		t.Fatalf("Docker page exposed management controls without capability: %s", body)
	}
}

func TestDockerTemplateIncludesReadOnlyAIAnalysisEntry(t *testing.T) {
	if !strings.Contains(productionDockerContent, `data-ai-analyze="docker"`) {
		t.Fatal("Docker page is missing the read-only AI anomaly analysis entry")
	}
}

func TestDockerPageEnablesDirectSSHModeForLinuxHost(t *testing.T) {
	services := NewTestServices()
	services.Hosts = hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "Direct Linux", ConnectionMode: "direct", OS: "linux", Enabled: true}), nil)
	services.Docker = dockerservice.NewService(dockerservice.NewMemoryStore())
	services.DockerController = &dockerservice.Controller{Hosts: services.Hosts, Direct: &remote.DirectResolver{}, SSH: remote.NewSSHClient(remote.SSHClientOptions{}), HostKey: func(string, net.Addr, ssh.PublicKey) error { return nil }}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/docker?host=host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Direct SSH") || !strings.Contains(response.Body.String(), "data-docker-access-mode") {
		t.Fatalf("Direct SSH Docker page did not render controls: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestDockerReadOnlyActionsHavePanelRoutes(t *testing.T) {
	for _, action := range []string{"compose_ps", "inspect", "networks", "network_inspect"} {
		if !dockerReadOnly(action) || dockerTaskMutating(action) {
			t.Fatalf("Docker action %q is not classified as a read-only Panel action", action)
		}
	}
	for _, action := range []string{"network_create", "network_remove"} {
		if !dockerTaskMutating(action) || dockerReadOnly(action) {
			t.Fatalf("Docker action %q is not classified as a mutating Panel action", action)
		}
	}
}

func TestDockerAuditMessageRecordsExecutionModeWithoutSecrets(t *testing.T) {
	if got := dockerExecutionMessage("docker operation completed", "ssh"); got != "docker operation completed (mode=ssh)" {
		t.Fatalf("SSH audit mode = %q", got)
	}
	if got := dockerExecutionMessage("docker operation completed", "unexpected"); got != "docker operation completed (mode=agent)" {
		t.Fatalf("default audit mode = %q", got)
	}
	if strings.Contains(strings.ToLower(dockerExecutionMessage("docker operation completed", "ssh")), "credential") {
		t.Fatal("Docker audit mode message contains credential material")
	}
}

func TestDockerSnapshotJSONPreservesDirectSSHMode(t *testing.T) {
	payload := dockerSnapshotJSON(dockerservice.Snapshot{Host: dockerservice.Host{AccessMode: "ssh"}})
	if payload["source"] != "ssh" || payload["accessMode"] != "ssh" {
		t.Fatalf("Direct SSH snapshot source = %#v", payload)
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
