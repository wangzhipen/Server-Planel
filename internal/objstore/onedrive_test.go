package objstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeGraph is enough of Microsoft sign-in and Graph for the OneDrive store.
type fakeGraph struct {
	mu       sync.Mutex
	files    map[string][]byte
	sessions map[string]*fakeSession
	refresh  string
	polls    int
	server   *httptest.Server
}

type fakeSession struct {
	path string
	data []byte
}

func newFakeGraph(t *testing.T) *fakeGraph {
	g := &fakeGraph{files: map[string][]byte{}, sessions: map[string]*fakeSession{}, refresh: "refresh-1"}
	g.server = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.server.Close)
	return g
}

func (g *fakeGraph) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := r.URL.Path
	switch {
	case strings.HasSuffix(p, "/oauth2/v2.0/devicecode"):
		_ = json.NewEncoder(w).Encode(map[string]any{"device_code": "dev-1", "user_code": "ABCD-EFGH", "verification_uri": "https://microsoft.com/devicelogin", "expires_in": 900, "interval": 1})
	case strings.HasSuffix(p, "/oauth2/v2.0/token"):
		_ = r.ParseForm()
		if r.Form.Get("grant_type") == "urn:ietf:params:oauth:grant-type:device_code" {
			g.polls++
			if g.polls < 2 {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "authorization_pending"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access-1", "refresh_token": g.refresh, "expires_in": 3600})
			return
		}
		if r.Form.Get("refresh_token") != g.refresh {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant", "error_description": "AADSTS70008: expired"})
			return
		}
		g.refresh = "refresh-2"
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access-2", "refresh_token": g.refresh, "expires_in": 3600})
	case strings.HasPrefix(p, "/session/"):
		session := g.sessions[strings.TrimPrefix(p, "/session/")]
		if session == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodDelete {
			delete(g.sessions, strings.TrimPrefix(p, "/session/"))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var start, end, total int
		fmt.Sscanf(r.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total)
		data, _ := io.ReadAll(r.Body)
		if start != len(session.data) || end-start+1 != len(data) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		session.data = append(session.data, data...)
		if len(session.data) == total {
			g.files[session.path] = session.data
			delete(g.sessions, strings.TrimPrefix(p, "/session/"))
			w.WriteHeader(http.StatusCreated)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	default:
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer access-") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"InvalidAuthenticationToken"}}`))
			return
		}
		if p == "/me/drive" {
			_, _ = w.Write([]byte(`{"driveType":"personal","owner":{"user":{"displayName":"Joan"}}}`))
			return
		}
		rest := strings.TrimPrefix(p, "/me/drive/root:/")
		item, action, _ := strings.Cut(rest, ":")
		switch {
		case action == "/content" && r.Method == http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			g.files[item] = data
			w.WriteHeader(http.StatusCreated)
		case action == "/content":
			data, ok := g.files[item]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(data)
		case action == "/createUploadSession":
			id := strconv.Itoa(len(g.sessions) + 1)
			g.sessions[id] = &fakeSession{path: item}
			_ = json.NewEncoder(w).Encode(map[string]any{"uploadUrl": g.server.URL + "/session/" + id})
		case r.Method == http.MethodDelete:
			if _, ok := g.files[item]; !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			delete(g.files, item)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet:
			data, ok := g.files[item]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = fmt.Fprintf(w, `{"size":%d}`, len(data))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}
}

func (g *fakeGraph) auth(refresh string) *OneDriveAuth {
	auth := NewOneDriveAuth(OneDriveGlobal, "consumers", "11111111-2222-3333-4444-555555555555", refresh)
	auth.LoginURL, auth.GraphURL, auth.Client = g.server.URL, g.server.URL, g.server.Client()
	return auth
}

func TestOneDriveDeviceLoginAndRoundTrip(t *testing.T) {
	graph := newFakeGraph(t)
	ctx := context.Background()
	auth := graph.auth("")
	login, err := auth.StartDeviceLogin(ctx)
	if err != nil || login.UserCode != "ABCD-EFGH" || login.DeviceCode != "dev-1" {
		t.Fatalf("start: %+v %v", login, err)
	}
	if state, err := auth.PollDeviceLogin(ctx, login.DeviceCode); state != DevicePending || err != nil {
		t.Fatalf("first poll: %s %v", state, err)
	}
	if state, err := auth.PollDeviceLogin(ctx, login.DeviceCode); state != DeviceDone || err != nil {
		t.Fatalf("second poll: %s %v", state, err)
	}
	if account, err := auth.Account(ctx); err != nil || account != "Joan" {
		t.Fatalf("account: %q %v", account, err)
	}
	store := OneDrive{Auth: auth, Folder: "/Apps/Server Panel", SpoolDir: t.TempDir()}
	if err := store.Check(ctx); err != nil {
		t.Fatalf("check: %v", err)
	}
	big := strings.Repeat("0123456789", 1_500_000) // 15 MB: two upload-session chunks
	for _, payload := range []string{"small copy", big} {
		writer, err := store.Create(ctx, "panel/copy.bin")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(writer, strings.NewReader(payload)); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if size, err := store.ObjectSize(ctx, "panel/copy.bin"); err != nil || size != int64(len(payload)) {
			t.Fatalf("size %d %v", size, err)
		}
		reader, err := store.Open(ctx, "panel/copy.bin")
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(reader)
		reader.Close()
		if string(data) != payload {
			t.Fatalf("read back %d bytes, want %d", len(data), len(payload))
		}
	}
	if _, ok := graph.files[url.PathEscape("Apps")+"/"+"Server Panel/panel/copy.bin"]; !ok {
		t.Fatalf("stored under %v", keys(graph.files))
	}
	if err := store.Remove(ctx, "panel/copy.bin"); err != nil {
		t.Fatal(err)
	}
	if err := store.Remove(ctx, "panel/copy.bin"); err != nil {
		t.Fatalf("remove missing: %v", err)
	}
}

func TestOneDriveRotatesAndReportsExpiredSignIn(t *testing.T) {
	graph := newFakeGraph(t)
	auth := graph.auth("refresh-1")
	var rotated string
	auth.OnRotate = func(token string) { rotated = token }
	store := OneDrive{Auth: auth, Folder: "backup", SpoolDir: t.TempDir()}
	if err := store.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rotated != "refresh-2" || auth.RefreshToken() != "refresh-2" {
		t.Fatalf("rotated %q, holds %q", rotated, auth.RefreshToken())
	}
	stale := graph.auth("refresh-1")
	if err := (OneDrive{Auth: stale, Folder: "backup"}).Check(context.Background()); !errors.Is(err, ErrOneDriveSignIn) {
		t.Fatalf("stale sign-in: %v", err)
	}
}

func TestOneDriveAbortAndSettings(t *testing.T) {
	graph := newFakeGraph(t)
	store := OneDrive{Auth: graph.auth("refresh-1"), Folder: "backup", SpoolDir: t.TempDir()}
	writer, err := store.Create(context.Background(), "cut.bin")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = writer.Write([]byte("half"))
	if err := Abort(writer, errors.New("source failed")); err == nil {
		t.Fatal("abort reported success")
	}
	if len(graph.files) != 0 {
		t.Fatalf("abort left %v", keys(graph.files))
	}
	for _, bad := range [][3]string{{"mars", "consumers", "11111111-2222-3333-4444-555555555555"}, {"global", "a/b", "11111111-2222-3333-4444-555555555555"}, {"global", "common", "not-a-guid"}} {
		if err := ValidOneDriveSettings(bad[0], bad[1], bad[2]); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%v accepted", bad)
		}
	}
	if _, err := store.item("../x"); !errors.Is(err, ErrInvalid) {
		t.Fatal("traversal accepted")
	}
}

func keys(m map[string][]byte) []string {
	out := []string{}
	for key := range m {
		out = append(out, key)
	}
	return out
}
