package objstore

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/net/webdav"
)

func davServer(t *testing.T) (*httptest.Server, webdav.FileSystem) {
	t.Helper()
	fs := webdav.NewMemFS()
	handler := &webdav.Handler{FileSystem: fs, LockSystem: webdav.NewMemLS()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "backup" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server, fs
}

func TestWebDAVStoreRoundTrip(t *testing.T) {
	server, fs := davServer(t)
	store := WebDAV{URL: server.URL + "/panel/backups/", Username: "backup", Password: "secret", Client: server.Client()}
	ctx := context.Background()
	if err := store.Check(ctx); err != nil {
		t.Fatalf("check: %v", err)
	}
	writer, err := store.Create(ctx, "host-1/2026/copy.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	payload := strings.Repeat("backup-data ", 100000)
	if _, err := io.Copy(writer, strings.NewReader(payload)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	size, err := store.ObjectSize(ctx, "host-1/2026/copy.tar.gz")
	if err != nil || size != int64(len(payload)) {
		t.Fatalf("size = %d, %v", size, err)
	}
	reader, err := store.Open(ctx, "host-1/2026/copy.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(reader)
	reader.Close()
	if string(data) != payload {
		t.Fatal("read back differs")
	}
	entries := listDav(t, fs, "/panel/backups/host-1/2026")
	if len(entries) != 1 || entries[0] != "copy.tar.gz" {
		t.Fatalf("folder holds %v, want only the finished copy", entries)
	}
	if err := store.Remove(ctx, "host-1/2026/copy.tar.gz"); err != nil {
		t.Fatal(err)
	}
	if err := store.Remove(ctx, "host-1/2026/copy.tar.gz"); err != nil {
		t.Fatalf("removing a missing object: %v", err)
	}
}

func TestWebDAVAbortLeavesNothing(t *testing.T) {
	server, fs := davServer(t)
	store := WebDAV{URL: server.URL + "/dav", Username: "backup", Password: "secret", Client: server.Client()}
	writer, err := store.Create(context.Background(), "x/cut.bin")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = writer.Write([]byte("half"))
	if err := Abort(writer, errors.New("source failed")); err == nil {
		t.Fatal("abort reported success")
	}
	if entries := listDav(t, fs, "/dav/x"); len(entries) != 0 {
		t.Fatalf("aborted upload left %v", entries)
	}
}

func TestWebDAVWrongPasswordAndBadAddress(t *testing.T) {
	server, _ := davServer(t)
	err := WebDAV{URL: server.URL + "/dav", Username: "backup", Password: "nope", Client: server.Client()}.Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "password") {
		t.Fatalf("wrong password: %v", err)
	}
	for _, address := range []string{"", "ftp://x/y", "https://user:pw@dav.example.com/x", "dav.example.com/x"} {
		if err := (WebDAV{URL: address}).Check(context.Background()); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: %v", address, err)
		}
	}
	if _, err := (WebDAV{URL: "https://dav.example.com/x"}).object("../etc/passwd"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("traversal: %v", err)
	}
}

func listDav(t *testing.T, fs webdav.FileSystem, dir string) []string {
	t.Helper()
	file, err := fs.OpenFile(context.Background(), dir, 0, 0)
	if err != nil {
		t.Fatalf("open %s: %v", dir, err)
	}
	defer file.Close()
	infos, err := file.Readdir(-1)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, info := range infos {
		names = append(names, info.Name())
	}
	return names
}
