package security

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPathExposed(t *testing.T) {
	spa := "<!doctype html><html><body class=\"app\">ref: x DB_PASSWORD=1</body></html>"
	for _, path := range []string{"/.env", "/.git/HEAD", "/actuator/env", "/metrics"} {
		if pathExposed(path, "x", "text/html; charset=utf-8", spa) || pathExposed(path, "x", "", spa) {
			t.Fatalf("%s: a single-page app's index counted as exposed", path)
		}
	}
	if !pathExposed("/.env", "=", "text/plain", "# app\nDB_PASSWORD=secret\n") || pathExposed("/.env", "=", "text/plain", "hello = world page") {
		t.Fatal(".env")
	}
	if !pathExposed("/.git/HEAD", "ref:", "", "ref: refs/heads/main\n") || !pathExposed("/.git/HEAD", "ref:", "", strings.Repeat("a", 40)) {
		t.Fatal("HEAD")
	}
	if !pathExposed("/phpinfo.php", "php version", "text/html", "<html><td>PHP Version 8.2</td>") {
		t.Fatal("phpinfo")
	}
	if !pathExposed("/metrics", "# HELP", "text/plain; version=0.0.4", "# HELP go_goroutines x\n") {
		t.Fatal("metrics")
	}
}

func TestSensitivePathsBehindSelfSignedCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.env" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("DB_PASSWORD=secret\n"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>ref: app</html>"))
	}))
	defer server.Close()
	address, _ := url.Parse(server.URL)
	found := probeSensitivePaths(context.Background(), "https://"+address.Host, true)
	if len(found) != 1 || found[0].Path != "/.env" {
		t.Fatalf("%+v", found)
	}
}
