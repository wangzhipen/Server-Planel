package web

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
)

func TestCredentialRoutesUseConfiguredResolverForWrites(t *testing.T) {
	resolver, err := credentials.NewResolver(
		credentials.NewMemoryRepository(),
		base64.StdEncoding.EncodeToString(make([]byte, 32)),
	)
	if err != nil {
		t.Fatal(err)
	}
	services := NewTestServices()
	services.Credentials = resolver
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v8/credentials", strings.NewReader(`{"username":"root","password":"secret"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	record := httptest.NewRecorder()
	server.ServeHTTP(record, request)
	if record.Code != http.StatusCreated || strings.Contains(record.Body.String(), "secret") {
		t.Fatalf("credential create status=%d body=%s", record.Code, record.Body.String())
	}
}
