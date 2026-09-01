package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReactCoreContractRoutesHaveGatewayPolicy(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "frontend", "contracts", "core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var name, method, path, permission string
	check := func() {
		if name == "" {
			return
		}
		policyMethod := method
		if policyMethod == "WS" {
			policyMethod = http.MethodGet
		}
		resolved := strings.NewReplacer(
			"{hostId}", "host-1", "{taskId}", "task-1", "{transferId}", "transfer-1",
			"{userId}", "user-1", "{backupId}", "backup-1",
			"{database}", "database-1", "{user}", "db-user-1",
		).Replace(path)
		if got, ok := v8RoutePermission(resolved, policyMethod); !ok || got != permission {
			t.Errorf("route %s %s %s policy=(%q,%v), contract permission=%q", name, method, path, got, ok, permission)
		}
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "- name:"):
			check()
			name, method, path, permission = strings.TrimSpace(strings.TrimPrefix(line, "- name:")), "", "", ""
		case strings.HasPrefix(line, "method:"):
			method = strings.TrimSpace(strings.TrimPrefix(line, "method:"))
		case strings.HasPrefix(line, "path:"):
			path = strings.TrimSpace(strings.TrimPrefix(line, "path:"))
		case strings.HasPrefix(line, "permission:"):
			permission = strings.TrimSpace(strings.TrimPrefix(line, "permission:"))
		}
	}
	check()
}

func TestReactCoreSessionHostSelectionPersistsOnlyAuthorizedHost(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v8/core/session/host", strings.NewReader(`{"hostId":"host-1"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"hostId":"host-1"`) {
		t.Fatalf("selection status=%d body=%s", response.Code, response.Body.String())
	}
	persisted, err := services.Auth.Session(context.Background(), session.Token)
	if err != nil || persisted.SelectedHostID != "host-1" {
		t.Fatalf("persisted selection=%q err=%v", persisted.SelectedHostID, err)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v8/core/session/host", strings.NewReader(`{"hostId":"missing"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("unauthorized selection status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestReactCoreCurrentGatewayUsesV8OnlyAtTheBrowserBoundary(t *testing.T) {
	cases := []struct {
		current string
		legacy  string
	}{
		{"/api/v8/core/dashboard", "/api/v4/dashboard"},
		{"/api/v8/core/hosts/host-1/workspace", "/api/v7/hosts/host-1/workspace"},
		{"/api/v8/core/hosts/host-1/monitor/current", "/api/v4/hosts/host-1/monitor/current"},
		{"/api/v8/core/features", "/api/v7/features"},
		{"/api/v8/core/transfers/transfer-1/start", "/api/v4/transfers/transfer-1/start"},
	}
	for _, item := range cases {
		got, ok := currentCorePath(item.current)
		if !ok || got != item.legacy {
			t.Errorf("currentCorePath(%q)=(%q,%v), want %q", item.current, got, ok, item.legacy)
		}
	}
	if _, ok := currentCorePath("/api/v4/hosts"); ok {
		t.Fatal("legacy path was accepted as a current Core route")
	}
}

func TestReactCoreCurrentHostsAreServedBehindGatewayAuth(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	unauthenticated := httptest.NewRecorder()
	server.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/api/v8/core/hosts", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d body=%s", unauthenticated.Code, unauthenticated.Body.String())
	}

	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	authenticated := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/core/hosts", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(authenticated, request)
	if authenticated.Code != http.StatusOK || !strings.Contains(authenticated.Body.String(), "host-1") {
		t.Fatalf("authenticated status=%d body=%s", authenticated.Code, authenticated.Body.String())
	}
}
