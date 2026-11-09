package web

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webassets "github.com/dapenginfo/server-panel-v4/web"
)

// A person uploads a photo for a theme set; anyone can read it by its ID (the
// sign-in page has no session), only its owner lists or removes it.
func TestBackdropPhotosUploadReadAndRemove(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	defer database.Close()
	services := NewTestServices()
	services.Database = database
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path string, body []byte, signedIn bool, origin string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, bytes.NewReader(body))
		if signedIn {
			request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		}
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		return response
	}
	jpeg := append([]byte{0xff, 0xd8, 0xff, 0xe0}, bytes.Repeat([]byte{1}, 64)...)
	if response := send(http.MethodPost, "/backdrop-photos/", jpeg, false, "http://example.com"); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous upload: %d", response.Code)
	}
	if response := send(http.MethodPost, "/backdrop-photos/", jpeg, true, "http://evil.test"); response.Code != http.StatusForbidden {
		t.Fatalf("cross-origin upload: %d", response.Code)
	}
	if response := send(http.MethodPost, "/backdrop-photos/", []byte("<svg onload=alert(1)>"), true, "http://example.com"); response.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-photo upload: %d", response.Code)
	}
	response := send(http.MethodPost, "/backdrop-photos/", jpeg, true, "http://example.com")
	var added struct {
		Photo backdropPhoto `json:"photo"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &added) != nil || !backdropPhotoID.MatchString(added.Photo.ID) {
		t.Fatalf("upload: %d %s", response.Code, response.Body.String())
	}
	read := send(http.MethodGet, added.Photo.URL, nil, false, "")
	if read.Code != http.StatusOK || read.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(read.Body.Bytes(), jpeg) {
		t.Fatalf("public read: %d %q", read.Code, read.Header().Get("Content-Type"))
	}
	if list := send(http.MethodGet, "/backdrop-photos/", nil, true, ""); !strings.Contains(list.Body.String(), added.Photo.ID) {
		t.Fatalf("list: %s", list.Body.String())
	}
	if response := send(http.MethodDelete, "/backdrop-photos/"+added.Photo.ID, nil, true, "http://example.com"); response.Code != http.StatusOK {
		t.Fatalf("remove: %d", response.Code)
	}
	if response := send(http.MethodGet, added.Photo.URL, nil, false, ""); response.Code != http.StatusNotFound {
		t.Fatalf("removed photo still served: %d", response.Code)
	}
	if response := send(http.MethodGet, "/backdrop-photos/../../etc/passwd", nil, false, ""); response.Code == http.StatusOK {
		t.Fatal("odd IDs must not be served")
	}
}

// The theme sets' library photos are served next to the React bundle, not
// retired with the old pages' static files.
func TestBackdropLibraryIsNotRetiredStatic(t *testing.T) {
	if isDeprecatedStaticAsset("/static/backdrops/s5.webp") || !isDeprecatedStaticAsset("/static/old.js") || isDeprecatedStaticAsset("/static/react/assets/a.js") {
		t.Fatal("static retirement rule is wrong")
	}
	if _, err := fs.Stat(webassets.StaticFS, "static/backdrops/s5.webp"); err != nil {
		t.Fatal("library photos are not embedded:", err)
	}
}
