package web

import (
	"bufio"
	"context"
	"database/sql"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	webassets "github.com/dapenginfo/server-panel-v4/web"
	_ "modernc.org/sqlite"
)

func TestNewServerUsesMaxAppliedSchemaVersion(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE schema_version (version INTEGER NOT NULL); INSERT INTO schema_version(version) VALUES (18), (19), (20), (21), (22), (23)`); err != nil {
		t.Fatal(err)
	}
	services := NewTestServices()
	services.Database = database
	server := NewServer(services)
	if got := server.runtimeMeta.DatabaseSchemaVersion; got != 23 {
		t.Fatalf("runtime schema version=%d, want max applied version 23", got)
	}
}

func TestRuntimeEndpointAndHeadersExposeOneReleaseIdentity(t *testing.T) {
	services := NewTestServices()
	services.StaticFS = webassets.StaticFS
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/runtime", nil)
	request.Host = "panel.example.test"
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(record, request)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"serverVersion":"development"`) {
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
	for _, want := range []string{`"panelScheme":"http"`, `"panelBaseURL":"http://panel.example.test"`, `"apiBasePath":"/api/v8"`, `"websocketScheme":"ws"`, `"agentEndpoint":"ws://panel.example.test/agent/v8/tunnel"`} {
		if !strings.Contains(record.Body.String(), want) {
			t.Fatalf("runtime network contract missing %s: %s", want, record.Body.String())
		}
	}
	if strings.Contains(record.Body.String(), `"apiKey"`) {
		t.Fatalf("runtime contract must not expose provider credentials: %s", record.Body.String())
	}
}

func TestRuntimeNetworkContractUsesTrustedForwardedHTTPS(t *testing.T) {
	services := NewTestServices()
	policy, err := ParseTrustedProxyPolicy("10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	services.ProxyPolicy = policy
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v8/runtime", nil)
	request.Host = "panel.example.test"
	request.RemoteAddr = "10.2.3.4:443"
	request.Header.Set("X-Forwarded-Proto", "https")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	record := httptest.NewRecorder()
	server.ServeHTTP(record, request)
	if record.Code != http.StatusOK {
		t.Fatalf("runtime status=%d body=%s", record.Code, record.Body.String())
	}
	for _, want := range []string{`"panelScheme":"https"`, `"panelBaseURL":"https://panel.example.test"`, `"websocketScheme":"wss"`, `"agentEndpoint":"wss://panel.example.test/agent/v8/tunnel"`} {
		if !strings.Contains(record.Body.String(), want) {
			t.Fatalf("https network contract missing %s: %s", want, record.Body.String())
		}
	}
}

func TestFeatureManifestRequiresAuthenticationAndHidesAdminFeatures(t *testing.T) {
	server := NewServer(NewTestServices())
	unauthenticated := httptest.NewRecorder()
	server.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/api/v8/features", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated features=%d", unauthenticated.Code)
	}
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/features", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	NewServer(services).ServeHTTP(record, request)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"docker"`) {
		t.Fatalf("admin features=%d %s", record.Code, record.Body.String())
	}
}

func TestRuntimeEventsSendsReadyAndReconnectEvents(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	services := NewTestServices()
	server := NewServer(services)
	httpServer := httptest.NewServer(server)
	defer httpServer.Close()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, httpServer.URL+"/api/v8/runtime/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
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
	readEvent("agentEndpoint")
	server.PublishRuntimeEvent("permissions.changed")
	readEvent("permissions.changed")
	readEvent("agentEndpoint")
	cancel()
}

func TestRuntimeEventsCloseWhenServerShutdownIsRequested(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	httpServer := httptest.NewServer(server)
	defer httpServer.Close()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodGet, httpServer.URL+"/api/v8/runtime/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response, err := http.DefaultClient.Do(request)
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

// The real React bundle is build output and not in git: CI builds it with
// scripts/build-bundle.sh before the Go tests, and locally this test runs only
// after that script.
func TestEmbeddedStaticAssetsAreServedByPanel(t *testing.T) {
	if _, err := fs.Stat(webassets.StaticFS, "static/react/index.html"); err != nil {
		t.Skip("web/static/react is not built; run bash scripts/build-bundle.sh to test the embedded bundle")
	}
	services := NewTestServices()
	services.StaticFS = webassets.StaticFS
	server := NewServer(services)
	if !server.frontendManifestOK {
		t.Fatalf("embedded frontend manifest does not match runtime asset hash %s; run bash scripts/build-bundle.sh (it builds the bundle and runs go run ./cmd/manifestgen)", server.runtimeMeta.FrontendHash)
	}
	for _, path := range []string{"/static/react/"} {
		record := httptest.NewRecorder()
		server.ServeHTTP(record, httptest.NewRequest(http.MethodGet, path, nil))
		if record.Code != http.StatusOK || record.Body.Len() == 0 {
			t.Fatalf("embedded asset %s=%d bytes=%d", path, record.Code, record.Body.Len())
		}
	}
}
