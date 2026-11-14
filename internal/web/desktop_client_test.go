package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopClientArtifactServesOnlyItsOwnFiles(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PANEL_RELEASE_DIR", root)
	server := &Server{}
	get := func(path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		server.desktopClientArtifact(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		return recorder
	}
	if code := get("/desktop/update.json").Code; code != http.StatusNotFound {
		t.Fatalf("a release without the client must say so, got %d", code)
	}
	if recorder := get("/desktop/changelog.json"); recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"release"`) {
		t.Fatalf("the built-in changelog must be served even without the client: %d", recorder.Code)
	}
	if recorder := get("/desktop/compat.json"); recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"minClient":"`+MinDesktopClient+`"`) {
		t.Fatalf("the oldest supported client must be declared even without the client files: %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := httptest.NewRecorder(); true {
		server.desktopClientArtifact(recorder, httptest.NewRequest(http.MethodPost, "/desktop/compat.json", nil))
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("compat.json is read-only, got %d", recorder.Code)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "desktop", "update.json"), []byte(`{"version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := get("/desktop/update.json").Code; code != http.StatusOK {
		t.Fatalf("update metadata not served: %d", code)
	}
	if code := get("/desktop/update-beta.json").Code; code != http.StatusNotFound {
		t.Fatalf("a release without a beta must say so, got %d", code)
	}
	if err := os.WriteFile(filepath.Join(root, "desktop", "update-beta.json"), []byte(`{"version":"1.1.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := get("/desktop/update-beta.json").Code; code != http.StatusOK {
		t.Fatalf("beta metadata not served: %d", code)
	}
	for _, path := range []string{"/desktop/../secret.txt", "/desktop/other.bin", "/desktop/"} {
		if code := get(path).Code; code != http.StatusNotFound {
			t.Fatalf("%s must not be served, got %d", path, code)
		}
	}
}
