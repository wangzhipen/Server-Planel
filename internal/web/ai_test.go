package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func TestAIProductionRuntimeRestoresServerOwnedConversationHistory(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "js", "ai-runtime.js"))
	if err != nil {
		t.Fatal(err)
	}
	content := string(source)
	for _, marker := range []string{"/api/v4/ai/conversations?limit=50", "loadConversation", "body.messages", "messagesToSend"} {
		if !strings.Contains(content, marker) {
			t.Fatalf("AI runtime must use server conversation history: missing %q", marker)
		}
	}
	if strings.Contains(content, "state.history") {
		t.Fatal("AI runtime must not use browser-owned message history as the source of truth")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestAIConversationAndStreamAPIIsUserScoped(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "pw", Enabled: true})
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "pw", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "ai.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	authService := auth.NewService(users, time.Hour)
	provider := ai.NewService(migrations.Database(), ai.Config{ProviderID: "test", ProviderName: "Test", BaseURL: "https://127.0.0.1", Model: "test-model", APIKey: "server-secret", AllowPrivate: true, HTTPClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Header.Get("Authorization") != "Bearer server-secret" {
			t.Errorf("authorization leaked or missing")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + `{"choices":[{"delta":{"content":"hello"}}]}` + "\n\ndata: [DONE]\n\n")), Request: request}, nil
	})}})
	server := NewServer(Services{Auth: authService, Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(), nil), AI: provider, StaticDir: filepath.Join("web", "static")})
	admin, _, err := authService.Login(context.Background(), "admin", "pw")
	if err != nil {
		t.Fatal(err)
	}
	member, _, err := authService.Login(context.Background(), "member", "pw")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v4/ai/conversations", strings.NewReader(`{"title":"diagnose"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("create=%d %s", response.Code, response.Body.String())
	}
	conversation, err := provider.CreateConversation(context.Background(), "admin", "diagnose", "")
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v4/ai/conversations/"+conversation.ID, nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("cross-user=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodPost, "/api/v4/ai/chat", strings.NewReader(`{"providerId":"test","conversationId":"`+conversation.ID+`","messages":[{"role":"user","content":"hello"}]}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"type":"done"`) || !strings.Contains(response.Body.String(), "hello") {
		t.Fatalf("chat=%d %s", response.Code, response.Body.String())
	}
}

func TestAIProviderManagementIsAdminOnlyAndRedacted(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "pw", Enabled: true})
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "pw", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "ai-prov.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	authService := auth.NewService(users, time.Hour)
	box, err := ai.NewSecretBox("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	if err != nil {
		t.Fatal(err)
	}
	store := ai.NewProviderStore(migrations.Database(), box)
	service := ai.NewService(migrations.Database(), ai.Config{})
	service.SetProviderStore(store)
	server := NewServer(Services{Auth: authService, Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(), nil), AI: service, StaticDir: filepath.Join("web", "static")})
	admin, _, _ := authService.Login(context.Background(), "admin", "pw")
	member, _, _ := authService.Login(context.Background(), "member", "pw")

	payload := `{"name":"dash","kind":"dashscope","baseUrl":"https://dashscope.example.com/v1","model":"qwen-plus","apiKey":"sk-plaintext-secret-123"}`
	// member cannot create providers
	request := httptest.NewRequest(http.MethodPost, "/api/v4/ai/providers", strings.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("member create=%d want 403", response.Code)
	}
	// admin can create
	request = httptest.NewRequest(http.MethodPost, "/api/v4/ai/providers", strings.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("admin create=%d %s", response.Code, response.Body.String())
	}
	// listing never exposes the plaintext key
	request = httptest.NewRequest(http.MethodGet, "/api/v4/ai/providers", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "sk-plaintext-secret-123") {
		t.Fatalf("provider list leaked key or failed: %d %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"hasKey":true`) {
		t.Fatalf("expected redacted hasKey marker: %s", response.Body.String())
	}
}

func TestAIProviderTestEndpointUsesManagedProvider(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/chat/completions" || request.Header.Get("Authorization") == "" {
			t.Fatalf("unexpected upstream request: %s %s", request.Method, request.URL.String())
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"id":"ok","choices":[{"message":{"content":"pong"}}]}`))
	}))
	defer upstream.Close()
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "pw", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "ai-provider-test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	box, err := ai.NewSecretBox("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	if err != nil {
		t.Fatal(err)
	}
	store := ai.NewProviderStore(migrations.Database(), box)
	service := ai.NewService(migrations.Database(), ai.Config{})
	service.SetProviderStore(store)
	server := NewServer(Services{Auth: auth.NewService(users, time.Hour), AI: service})
	session, _, err := server.services.Auth.Login(context.Background(), "admin", "pw")
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"name":"local","baseUrl":"` + upstream.URL + `/v1","model":"test","apiKey":"key"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v4/ai/providers", strings.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("save provider=%d %s", response.Code, response.Body.String())
	}
	var saved struct {
		Provider ai.ProviderPublic `json:"provider"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &saved); err != nil || saved.Provider.ID == "" {
		t.Fatalf("provider response=%s err=%v", response.Body.String(), err)
	}
	request = httptest.NewRequest(http.MethodPost, "/api/v4/ai/providers/"+saved.Provider.ID+"/test", strings.NewReader(`{}`))
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("test provider=%d %s", response.Code, response.Body.String())
	}
}

func TestAIProviderCapabilityOverrideIsAdminOnlyAndExpires(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "pw", Enabled: true})
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "pw", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "ai-capability-override.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	authService := auth.NewService(users, time.Hour)
	service := ai.NewService(migrations.Database(), ai.Config{ProviderID: "lingyun", ProviderName: "LingYun", Model: "gpt-5.5", BaseURL: "https://provider.example.com", APIKey: "server-secret"})
	if err := service.SaveProviderCapability(context.Background(), ai.CapabilityReport{Provider: "lingyun", Model: "gpt-5.5", Chat: true, Stream: true, Tools: true, JSONMode: true}); err != nil {
		t.Fatal(err)
	}
	server := NewServer(Services{Auth: authService, Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(), nil), AI: service, StaticDir: filepath.Join("web", "static")})
	admin, _, err := authService.Login(context.Background(), "admin", "pw")
	if err != nil {
		t.Fatal(err)
	}
	member, _, err := authService.Login(context.Background(), "member", "pw")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v4/ai/providers/lingyun/capability-override"
	payload := `{"model":"gpt-5.5","supportsToolsOverride":false,"reason":"Release Gate fallback validation","expiresInHours":1}`
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("member override=%d want 403", response.Code)
	}

	request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"supportsToolsOverride":false`) {
		t.Fatalf("admin override=%d %s", response.Code, response.Body.String())
	}
	report, known := service.ProviderCapability(context.Background(), "lingyun", "gpt-5.5")
	if !known || report.Tools {
		t.Fatalf("override did not affect router capability: known=%v report=%+v", known, report)
	}

	request = httptest.NewRequest(http.MethodDelete, path+"?model=gpt-5.5", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("delete override=%d %s", response.Code, response.Body.String())
	}
	report, known = service.ProviderCapability(context.Background(), "lingyun", "gpt-5.5")
	if !known || !report.Tools {
		t.Fatalf("delete did not restore router capability: known=%v report=%+v", known, report)
	}
}

func TestAISuggestRequiresAuthAndReturnsRiskLevels(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "pw", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "ai-suggest.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	authService := auth.NewService(users, time.Hour)
	service := ai.NewService(migrations.Database(), ai.Config{})
	server := NewServer(Services{Auth: authService, Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "h1", OS: "linux", Enabled: true}), map[string][]string{"member": {"h1"}}), AI: service, StaticDir: filepath.Join("web", "static")})

	// unauthenticated is rejected
	request := httptest.NewRequest(http.MethodGet, "/api/v4/ai/suggest?hostId=h1&topic=cpu", nil)
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauth suggest=%d want 401", response.Code)
	}
	member, _, _ := authService.Login(context.Background(), "member", "pw")
	request = httptest.NewRequest(http.MethodGet, "/api/v4/ai/suggest?hostId=h1&topic=cpu", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"risk"`) || !strings.Contains(response.Body.String(), `"command"`) {
		t.Fatalf("suggest=%d %s", response.Code, response.Body.String())
	}
}

func TestAIOpsAnalysisReportsMissingProvider(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "pw", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "ai-ops-empty.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	authService := auth.NewService(users, time.Hour)
	service := ai.NewService(migrations.Database(), ai.Config{})
	server := NewServer(Services{Auth: authService, Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "h1", OS: "linux", Enabled: true}), map[string][]string{"member": {"h1"}}), AI: service, StaticDir: filepath.Join("web", "static")})
	session, _, _ := authService.Login(context.Background(), "member", "pw")
	request := httptest.NewRequest(http.MethodPost, "/api/v4/ai/ops-analysis", strings.NewReader(`{"hostId":"h1"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "provider") {
		t.Fatalf("missing provider response=%d body=%s", response.Code, response.Body.String())
	}
}

func TestAIOpsAnalysisSendsReadOnlyStructuredContext(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "pw", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "ai-ops-context.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	var body string
	provider := ai.NewService(migrations.Database(), ai.Config{ProviderID: "test", ProviderName: "Test", BaseURL: "https://127.0.0.1", Model: "test-model", APIKey: "server-secret", AllowPrivate: true, Context: func(context.Context, string, string, string, string) (string, error) {
		return "logs: recent=1 source=agent level=info\nread-only", nil
	}, HTTPClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		content, _ := io.ReadAll(request.Body)
		body = string(content)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + `{"choices":[{"delta":{"content":"ok"}}]}` + "\n\ndata: [DONE]\n\n")), Request: request}, nil
	})}})
	authService := auth.NewService(users, time.Hour)
	server := NewServer(Services{Auth: authService, Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "h1", OS: "linux", Enabled: true}), map[string][]string{"member": {"h1"}}), AI: provider, StaticDir: filepath.Join("web", "static")})
	session, _, _ := authService.Login(context.Background(), "member", "pw")
	request := httptest.NewRequest(http.MethodPost, "/api/v4/ai/ops-analysis", strings.NewReader(`{"hostId":"h1","providerId":"test"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(body, "logs: recent=1") || strings.Contains(body, "password=") {
		t.Fatalf("ops context response=%d body=%s providerBody=%s", response.Code, response.Body.String(), body)
	}
}

func TestFallbackUsesProductionMCPGatewayPermissionBoundary(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		messages, _ := payload["messages"].([]any)
		writer.Header().Set("Content-Type", "application/json")
		if len(messages) <= 2 {
			_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"{\"tool\":\"test.host.info\",\"arguments\":{}}"}}]}`))
			return
		}
		encoded, _ := json.Marshal(messages)
		if !strings.Contains(string(encoded), "MCP tool invocation failed") {
			t.Fatalf("fallback did not receive gateway denial: %s", encoded)
		}
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"permission preserved"}}]}`))
	}))
	defer upstream.Close()
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "fallback-gateway.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "pw", Enabled: true})
	authService := auth.NewService(users, time.Hour)
	hostResolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Enabled: true}), map[string][]string{"member": {}})
	aiService := ai.NewService(migrations.Database(), ai.Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	registry := mcp.NewRegistry(nil)
	if err := registry.Register(webMCPConnector{}); err != nil {
		t.Fatal(err)
	}
	if err := aiService.SaveProviderCapability(context.Background(), ai.CapabilityReport{Provider: "test", Model: "test-model", Chat: true, Stream: true, Tools: false}); err != nil {
		t.Fatal(err)
	}
	server := NewServer(Services{Database: migrations.Database(), Auth: authService, Hosts: hostResolver, AI: aiService, MCPRegistry: registry, MCP: mcp.NewGateway(registry, hostResolver, &webMCPAudit{})})
	var output strings.Builder
	if err := aiService.Stream(context.Background(), "member", ai.ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ai.ChatMessage{{Role: "user", Content: "check"}}}, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "permission preserved") || server == nil {
		t.Fatalf("fallback gateway permission test failed: %q", output.String())
	}
}
