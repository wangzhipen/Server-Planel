package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

func TestReactBundleIsServedFromCacheableVersionedURLs(t *testing.T) {
	services := NewTestServices()
	services.StaticFS = fstest.MapFS{
		"static/react/index.html":            &fstest.MapFile{Data: []byte(`<script type="module" src="/static/react/assets/index.js"></script><link href="/static/react/assets/index.css">`)},
		"static/react/assets/index.js":       &fstest.MapFile{Data: []byte(`import("./chunks/page.js")`)},
		"static/react/assets/chunks/page.js": &fstest.MapFile{Data: []byte(`export const page = 1`)},
	}
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/app/", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	page := httptest.NewRecorder()
	server.ServeHTTP(page, request)
	match := regexp.MustCompile(`"/static/react/v/([0-9a-f]{12})/assets/index.js"`).FindStringSubmatch(page.Body.String())
	if page.Code != http.StatusOK || match == nil || !strings.Contains(page.Body.String(), "/static/react/v/"+match[1]+"/assets/index.css") {
		t.Fatalf("app page=%d body=%q", page.Code, page.Body.String())
	}

	chunk := httptest.NewRecorder()
	server.ServeHTTP(chunk, httptest.NewRequest(http.MethodGet, "/static/react/v/"+match[1]+"/assets/chunks/page.js", nil))
	if chunk.Code != http.StatusOK || chunk.Body.String() != "export const page = 1" || !strings.Contains(chunk.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("chunk=%d cache=%q body=%q", chunk.Code, chunk.Header().Get("Cache-Control"), chunk.Body.String())
	}

	for _, path := range []string{"/static/react/v/000000000000/assets/index.js", "/static/react/v/" + match[1] + "/index.html", "/static/react/v/" + match[1] + "/assets/../index.html"} {
		stale := httptest.NewRecorder()
		server.ServeHTTP(stale, httptest.NewRequest(http.MethodGet, path, nil))
		if stale.Code == http.StatusOK {
			t.Fatalf("%s served %q", path, stale.Body.String())
		}
	}
}
