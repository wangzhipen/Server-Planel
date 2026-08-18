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
