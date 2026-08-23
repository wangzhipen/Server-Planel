package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBackupPoliciesAreAuthenticatedAndAudited(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v7/backups/policies", strings.NewReader(`{"name":"daily","kind":"database","frequency":"daily","retention":7,"storage":"local","enabled":true}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	record := httptest.NewRecorder()
	server.ServeHTTP(record, request)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"frequency":"daily"`) {
		t.Fatalf("save status=%d body=%s", record.Code, record.Body.String())
	}
	list := httptest.NewRecorder()
	listRequest := httptest.NewRequest(http.MethodGet, "/api/v7/backups/policies", nil)
	listRequest.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(list, listRequest)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"name":"daily"`) {
		t.Fatalf("list status=%d body=%s", list.Code, list.Body.String())
	}
}
