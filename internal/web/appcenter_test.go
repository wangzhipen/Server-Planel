package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestApplicationCatalogRequiresSessionAndReturnsServerOwnedTemplates(t *testing.T) {
	server := NewServer(NewTestServices())
	unauthenticated := httptest.NewRecorder()
	server.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/api/v4/apps/catalog", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated catalog response=%d", unauthenticated.Code)
	}
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v4/apps/catalog", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "wordpress") || !strings.Contains(response.Body.String(), "/opt/server-panel/compose/apps") {
		t.Fatalf("catalog response=%d body=%s", response.Code, response.Body.String())
	}
}
