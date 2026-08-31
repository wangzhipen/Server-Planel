package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestV8ApplicationCatalogUsesOfficialTemplates(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v8/apps?q=redis", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"id":"redis"`) || strings.Contains(response.Body.String(), "password") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}
