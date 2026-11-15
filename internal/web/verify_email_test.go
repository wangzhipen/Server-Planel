package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestVerifyEmailPageNeedsAPostAndRefusesBadLinks(t *testing.T) {
	server := NewServer(NewTestServices())
	get := httptest.NewRecorder()
	server.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/verify-email?t=abc", nil))
	body := get.Body.String()
	// Opening the link (or a mail scanner fetching it) only shows a button.
	if get.Code != http.StatusOK || !strings.Contains(body, `name="t" value="abc"`) || !strings.Contains(body, `method="post"`) {
		t.Fatalf("GET status=%d body=%s", get.Code, body)
	}
	if policy := get.Header().Get("Referrer-Policy"); policy != "no-referrer" {
		t.Fatalf("token may leak through Referer: %q", policy)
	}
	empty := httptest.NewRecorder()
	server.ServeHTTP(empty, httptest.NewRequest(http.MethodGet, "/verify-email", nil))
	if strings.Contains(empty.Body.String(), `method="post"`) {
		t.Fatal("a link without a token offers to verify")
	}
	escaped := httptest.NewRecorder()
	server.ServeHTTP(escaped, httptest.NewRequest(http.MethodGet, "/verify-email?t="+url.QueryEscape(`"><script>x</script>`), nil))
	if strings.Contains(escaped.Body.String(), "<script>x</script>") {
		t.Fatal("token not escaped")
	}
	cross := httptest.NewRequest(http.MethodPost, "/verify-email", strings.NewReader("t=abc"))
	cross.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cross.Header.Set("Origin", "https://evil.example")
	crossRecord := httptest.NewRecorder()
	server.ServeHTTP(crossRecord, cross)
	if crossRecord.Code != http.StatusForbidden {
		t.Fatalf("cross-origin post status=%d", crossRecord.Code)
	}
	// The memory store has no email verification, so the post fails closed.
	post := httptest.NewRequest(http.MethodPost, "/verify-email", strings.NewReader("t=abc"))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRecord := httptest.NewRecorder()
	server.ServeHTTP(postRecord, post)
	if postRecord.Code == http.StatusOK {
		t.Fatalf("unverifiable post succeeded: %s", postRecord.Body.String())
	}
	put := httptest.NewRecorder()
	server.ServeHTTP(put, httptest.NewRequest(http.MethodPut, "/verify-email", nil))
	if put.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT status=%d", put.Code)
	}
}
