package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticAssetsAreServedCompressed(t *testing.T) {
	dir := t.TempDir()
	script := strings.Repeat("console.log('server panel');\n", 2000)
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	handler := revalidatingFileServer(dir)
	request := httptest.NewRequest(http.MethodGet, "/index.js", nil)
	request.Header.Set("Accept-Encoding", "gzip, br")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Header().Get("Content-Encoding") != "gzip" || recorder.Body.Len() >= len(script)/4 {
		t.Fatalf("encoding %q, %d bytes", recorder.Header().Get("Content-Encoding"), recorder.Body.Len())
	}
	reader, err := gzip.NewReader(bytes.NewReader(recorder.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if plain, _ := io.ReadAll(reader); string(plain) != script {
		t.Fatal("decompressed body differs")
	}
	again := httptest.NewRequest(http.MethodGet, "/index.js", nil)
	again.Header.Set("Accept-Encoding", "gzip")
	again.Header.Set("If-None-Match", recorder.Header().Get("ETag"))
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, again)
	if second.Code != http.StatusNotModified {
		t.Fatalf("revalidation = %d", second.Code)
	}
	plainRequest := httptest.NewRequest(http.MethodGet, "/index.js", nil)
	plain := httptest.NewRecorder()
	handler.ServeHTTP(plain, plainRequest)
	if plain.Header().Get("Content-Encoding") != "" || plain.Body.String() != script {
		t.Fatal("clients without gzip get the plain file")
	}
}
