package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// B7-01: outside callers get the status only; this machine gets the build identity.
func TestHealthHidesBuildIdentityFromOutside(t *testing.T) {
	server := NewServer(NewTestServices())
	get := func(remote string) string {
		request := httptest.NewRequest(http.MethodGet, "/health", nil)
		request.RemoteAddr = remote
		record := httptest.NewRecorder()
		server.ServeHTTP(record, request)
		if record.Code != http.StatusOK {
			t.Fatalf("%s: %d", remote, record.Code)
		}
		return record.Body.String()
	}
	outside := get("203.0.113.9:4000")
	if !strings.Contains(outside, `"status"`) || strings.Contains(outside, "commit") || strings.Contains(outside, "Hash") || strings.Contains(outside, "version") {
		t.Fatalf("outside answer: %s", outside)
	}
	if local := get("127.0.0.1:4000"); !strings.Contains(local, "commit") || !strings.Contains(local, "version") {
		t.Fatalf("local answer: %s", local)
	}
}
