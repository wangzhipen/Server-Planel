package backupcenter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/webdav"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/objstore"
)

// fakeMicrosoft signs in at once and keeps uploaded files in memory.
func fakeMicrosoft(t *testing.T) (*httptest.Server, map[string][]byte) {
	files := map[string][]byte{}
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/devicecode"):
			_ = json.NewEncoder(w).Encode(map[string]any{"device_code": "dev", "user_code": "CODE-1", "verification_uri": "https://microsoft.com/devicelogin", "expires_in": 900, "interval": 0})
		case strings.HasSuffix(r.URL.Path, "/token"):
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access", "refresh_token": "refresh-token", "expires_in": 3600})
		case r.URL.Path == "/me/drive":
			_, _ = w.Write([]byte(`{"owner":{"user":{"displayName":"Joan","email":"joan@example.com"}}}`))
		default:
			item, action, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/me/drive/root:/"), ":")
			switch {
			case r.Method == http.MethodPut && action == "/content":
				data, _ := io.ReadAll(r.Body)
				files[item] = data
				w.WriteHeader(http.StatusCreated)
			case r.Method == http.MethodGet && action == "/content":
				_, _ = w.Write(files[item])
			case r.Method == http.MethodDelete:
				delete(files, item)
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		}
	}))
	t.Cleanup(server.Close)
	previous := newDriveAuth
	newDriveAuth = func(cloud, tenant, clientID, refresh string) *objstore.OneDriveAuth {
		auth := objstore.NewOneDriveAuth(cloud, tenant, clientID, refresh)
		auth.LoginURL, auth.GraphURL, auth.Client = server.URL, server.URL, server.Client()
		return auth
	}
	t.Cleanup(func() { newDriveAuth = previous })
	return server, files
}

func TestOffsiteOneDriveSignInAndSave(t *testing.T) {
	offsite, _, _, _ := newOffsiteFixture(t)
	offsite.open = nil
	offsite.SpoolDir = t.TempDir()
	fakeMicrosoft(t)
	ctx := context.Background()
	admin := hosts.User{ID: "admin", Role: "admin"}
	const app = "11111111-2222-3333-4444-555555555555"
	if _, err := offsite.SaveTarget(ctx, admin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "OneDrive", Kind: OffsiteOneDrive, ClientID: app}}); err == nil || !strings.Contains(err.Error(), "sign in") {
		t.Fatalf("saved without a sign-in: %v", err)
	}
	started, err := offsite.StartOneDriveLogin(ctx, admin, "", "", app)
	if err != nil || started.UserCode != "CODE-1" {
		t.Fatalf("start: %+v %v", started, err)
	}
	if _, err := offsite.PollOneDriveLogin(ctx, hosts.User{ID: "other", Role: "admin"}, started.ID); err == nil {
		t.Fatal("another admin polled this sign-in")
	}
	state, err := offsite.PollOneDriveLogin(ctx, admin, started.ID)
	if err != nil || state.State != objstore.DeviceDone || !strings.Contains(state.Account, "Joan") {
		t.Fatalf("poll: %+v %v", state, err)
	}
	target, err := offsite.SaveTarget(ctx, admin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "OneDrive", Kind: OffsiteOneDrive, ClientID: app, Scope: "all"}, Authorization: started.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !target.HasSecret || target.Tenant != "consumers" || target.Cloud != "global" || target.Path != "/Apps/ServerPanel" || !strings.Contains(target.Account, "Joan") {
		t.Fatalf("saved %+v", target)
	}
	_, sealed, _ := offsite.Store.GetTarget(ctx, target.ID)
	if secret, _ := offsite.secret(sealed); secret.RefreshToken != "refresh-token" {
		t.Fatalf("refresh token not kept: %+v", secret)
	}
	if _, err := offsite.SaveTarget(ctx, admin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "OneDrive", Kind: OffsiteOneDrive, ClientID: app, Scope: "all"}, Authorization: started.ID}); err == nil {
		t.Fatal("a sign-in was used twice")
	}
	edited := target
	edited.Name, edited.Path = "OneDrive backups", "/Backups/panel"
	if _, err := offsite.SaveTarget(ctx, admin, OffsiteTargetInput{OffsiteTarget: edited}); err != nil {
		t.Fatalf("edit keeping the sign-in: %v", err)
	}
	edited.ClientID = "99999999-2222-3333-4444-555555555555"
	if _, err := offsite.SaveTarget(ctx, admin, OffsiteTargetInput{OffsiteTarget: edited}); err == nil {
		t.Fatal("changed app kept the old sign-in")
	}
	edited = target
	edited.Kind = OffsiteSFTP
	if _, err := offsite.SaveTarget(ctx, admin, OffsiteTargetInput{OffsiteTarget: edited}); err == nil {
		t.Fatal("a saved target changed its type")
	}
	store, err := offsite.storeFor(target, offsiteSecret{RefreshToken: "refresh-token"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Check(ctx); err != nil {
		t.Fatalf("stored target check: %v", err)
	}
}

func TestOffsiteWebDAVSave(t *testing.T) {
	offsite, _, _, _ := newOffsiteFixture(t)
	offsite.open = nil
	handler := &webdav.Handler{FileSystem: webdav.NewMemFS(), LockSystem: webdav.NewMemLS()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); user != "nas" || pass != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	ctx := context.Background()
	admin := hosts.User{ID: "admin", Role: "admin"}
	input := OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "NAS", Kind: OffsiteWebDAV, Endpoint: server.URL + "/backup", Username: "nas"}, Password: "wrong"}
	if _, err := offsite.SaveTarget(ctx, admin, input); err == nil {
		t.Fatal("saved with a wrong password")
	}
	input.Password = "pw"
	// A plain-http address may not carry a password; httptest is http.
	if _, err := offsite.SaveTarget(ctx, admin, input); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("password over http: %v", err)
	}
	if _, err := offsite.SaveTarget(ctx, admin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "NAS", Kind: OffsiteWebDAV, Endpoint: "not a url"}}); err == nil {
		t.Fatal("bad address saved")
	}
	tls := httptest.NewTLSServer(server.Config.Handler)
	defer tls.Close()
	offsite.open = func(target OffsiteTarget, secret offsiteSecret) (objstore.Store, error) {
		return objstore.WebDAV{URL: target.Endpoint, Username: target.Username, Password: secret.Password, Client: tls.Client()}, nil
	}
	input.Endpoint = tls.URL + "/backup"
	target, err := offsite.SaveTarget(ctx, admin, input)
	if err != nil || !target.HasSecret {
		t.Fatalf("save: %+v %v", target, err)
	}
}
