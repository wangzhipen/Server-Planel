package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestReactReleaseAppRequiresAuthAndServesEmbeddedIndex(t *testing.T) {
	services := NewTestServices()
	services.StaticFS = fstest.MapFS{
		"static/react/index.html": &fstest.MapFile{Data: []byte("<html><body>v8-react-release</body></html>")},
	}
	server := NewServer(services)
	unauthenticated := httptest.NewRecorder()
	server.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/app", nil))
	if unauthenticated.Code != http.StatusFound || unauthenticated.Header().Get("Location") != "/login" {
		t.Fatalf("unauthenticated app=%d location=%q", unauthenticated.Code, unauthenticated.Header().Get("Location"))
	}

	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/app/dashboard", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	authenticated := httptest.NewRecorder()
	server.ServeHTTP(authenticated, request)
	if authenticated.Code != http.StatusOK || !strings.Contains(authenticated.Body.String(), "v8-react-release") {
		t.Fatalf("authenticated app=%d body=%q", authenticated.Code, authenticated.Body.String())
	}
}
