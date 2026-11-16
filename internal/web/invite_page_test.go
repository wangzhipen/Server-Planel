package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/api"
)

func TestInvitePageFailsClosedAndKeepsTheTokenToItself(t *testing.T) {
	server := NewServer(NewTestServices())
	get := httptest.NewRecorder()
	server.ServeHTTP(get, httptest.NewRequest(http.MethodGet, api.InvitePath+"?t="+url.QueryEscape(`"><script>x</script>`), nil))
	if policy := get.Header().Get("Referrer-Policy"); policy != "no-referrer" {
		t.Fatalf("token may leak through Referer: %q", policy)
	}
	body := get.Body.String()
	if strings.Contains(body, "<script>x</script>") || strings.Contains(body, `name="password"`) {
		t.Fatalf("a link that cannot be checked shows the form or echoes the token: %d", get.Code)
	}
	// The memory store keeps no invitations: the page says so.
	if get.Code != http.StatusServiceUnavailable {
		t.Fatalf("unsupported store status=%d", get.Code)
	}
	if record := postForm(server, api.InvitePath, "t=abc&username=someone&password=x&confirm=x", "https://evil.example"); record.Code != http.StatusForbidden {
		t.Fatalf("cross-origin post status=%d", record.Code)
	}
	limited := false
	for i := 0; i < 30 && !limited; i++ {
		limited = postForm(server, api.InvitePath, "t=abc&username=someone&password=x&confirm=x", "").Code == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("invitation posts from one address are never limited")
	}
	put := httptest.NewRecorder()
	server.ServeHTTP(put, httptest.NewRequest(http.MethodPut, api.InvitePath, nil))
	if put.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT status=%d", put.Code)
	}
}
