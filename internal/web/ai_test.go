package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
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
