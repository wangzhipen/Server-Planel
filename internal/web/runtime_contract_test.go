package web

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	webassets "github.com/dapenginfo/server-panel-v4/web"
)

func TestRuntimeEndpointAndHeadersExposeOneReleaseIdentity(t *testing.T) {
	services := NewTestServices()
	services.StaticFS = webassets.StaticFS
	server := NewServer(services)
	record := httptest.NewRecorder()
	server.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v7/runtime", nil))
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"serverVersion":"v8.9.0"`) {
		t.Fatalf("runtime response=%d %s", record.Code, record.Body.String())
	}
	for _, header := range []string{"X-ServerPanel-Version", "X-ServerPanel-Commit", "X-API-Contract", "X-Request-ID"} {
		if strings.TrimSpace(record.Header().Get(header)) == "" {
			t.Fatalf("runtime header %s missing", header)
		}
	}
	if record.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("runtime cache=%q", record.Header().Get("Cache-Control"))
	}
}

func TestFeatureManifestRequiresAuthenticationAndHidesAdminFeatures(t *testing.T) {
	server := NewServer(NewTestServices())
	unauthenticated := httptest.NewRecorder()
	server.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/api/v7/features", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated features=%d", unauthenticated.Code)
	}
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v7/features", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	NewServer(services).ServeHTTP(record, request)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"docker"`) {
		t.Fatalf("admin features=%d %s", record.Code, record.Body.String())
	}
}

func TestRuntimeEventsSendsReadyAndReconnectEvents(t *testing.T) {
	server := NewServer(NewTestServices())
	httpServer := httptest.NewServer(server)
	defer httpServer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, httpServer.URL+"/api/v7/runtime/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	readEvent := func(want string) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		var data strings.Builder
		for time.Now().Before(deadline) {
			line, readErr := reader.ReadString('\n')
			if readErr != nil {
				t.Fatal(readErr)
			}
			data.WriteString(line)
			if strings.Contains(data.String(), want) {
				return
			}
		}
		t.Fatalf("SSE did not send %s: %s", want, data.String())
	}
	readEvent("runtime.ready")
	server.PublishRuntimeEvent("permissions.changed")
	readEvent("permissions.changed")
	cancel()
}

func TestRuntimeEventsCloseWhenServerShutdownIsRequested(t *testing.T) {
	server := NewServer(NewTestServices())
	httpServer := httptest.NewServer(server)
	defer httpServer.Close()
	response, err := http.Get(httpServer.URL + "/api/v7/runtime/events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	for i := 0; i < 3; i++ {
		if _, err = reader.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}
	server.ShutdownRuntimeEvents()
	done := make(chan error, 1)
	go func() {
		_, readErr := reader.ReadString('\n')
		done <- readErr
	}()
	select {
	case readErr := <-done:
		if readErr == nil {
			t.Fatal("runtime SSE remained open after shutdown")
		}
	case <-time.After(time.Second):
		t.Fatal("runtime SSE did not close after shutdown")
	}
}

func TestEmbeddedStaticAssetsAreServedByPanel(t *testing.T) {
	services := NewTestServices()
	services.StaticFS = webassets.StaticFS
	server := NewServer(services)
	if !server.frontendManifestOK {
		t.Fatalf("embedded frontend manifest does not match runtime asset hash %s", server.runtimeMeta.FrontendHash)
	}
	for _, path := range []string{"/static/js/api-client.js", "/static/generated/api-contract.js", "/static/generated/v8-hosts-api.js", "/static/js/v8-hosts-runtime.js", "/static/css/styles.css"} {
		record := httptest.NewRecorder()
		server.ServeHTTP(record, httptest.NewRequest(http.MethodGet, path, nil))
		if record.Code != http.StatusOK || record.Body.Len() == 0 {
			t.Fatalf("embedded asset %s=%d bytes=%d", path, record.Code, record.Body.Len())
		}
	}
}
