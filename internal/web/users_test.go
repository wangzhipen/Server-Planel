package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func TestUserAPIIsAdminOnlyAndHostGrantIsEnforced(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "users-web.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	db := migrations.Database()
	authService := auth.NewService(auth.NewSQLiteStore(db), time.Hour)
	if _, err := authService.BootstrapAdmin(context.Background(), "root", "root-pass"); err != nil {
		t.Fatal(err)
	}
	// seed a host
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.Exec(`INSERT OR IGNORE INTO hosts (id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at) VALUES ('h1','h1','127.0.0.1',22,3389,'linux','physical','auto','direct',NULL,1,?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	hostResolver := hosts.NewSQLiteAccessResolver(db)
	server := NewServer(Services{Auth: authService, Hosts: hostResolver, StaticDir: filepath.Join("web", "static")})

	admin, _, _ := authService.Login(context.Background(), "root", "root-pass")

	// admin creates a member
	create := httptest.NewRequest(http.MethodPost, "/api/v4/users", strings.NewReader(`{"username":"carol","password":"carol-pass","role":"member"}`))
	create.Header.Set("Content-Type", "application/json")
	create.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, create)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create=%d %s", rec.Code, rec.Body.String())
	}

	member, _, _ := authService.Login(context.Background(), "carol", "carol-pass")

	// member cannot list users
	listReq := httptest.NewRequest(http.MethodGet, "/api/v4/users", nil)
	listReq.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, listReq)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member list users=%d want 403", rec.Code)
	}

	// member cannot access unauthorized host
	denied := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/h1/monitor/current", nil)
	denied.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, denied)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member unauthorized host=%d want 403", rec.Code)
	}

	// admin grants host to member via user API
	var usersBody struct {
		Users []struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		} `json:"users"`
	}
	listReq = httptest.NewRequest(http.MethodGet, "/api/v4/users", nil)
	listReq.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, listReq)
	if err := json.Unmarshal(rec.Body.Bytes(), &usersBody); err != nil {
		t.Fatal(err)
	}
	var carolID string
	for _, u := range usersBody.Users {
		if u.Username == "carol" {
			carolID = u.ID
		}
	}
	grant := httptest.NewRequest(http.MethodPost, "/api/v4/users/"+carolID+"/hosts", strings.NewReader(`{"hostId":"h1"}`))
	grant.Header.Set("Content-Type", "application/json")
	grant.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, grant)
	if rec.Code != http.StatusOK {
		t.Fatalf("grant=%d %s", rec.Code, rec.Body.String())
	}

	// member can now access the authorized host (auth passes; monitor may be unavailable but not 403)
	allowed := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/h1", nil)
	allowed.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, allowed)
	if rec.Code == http.StatusForbidden {
		t.Fatalf("member authorized host should not be 403, got %d", rec.Code)
	}

	// revoke takes effect immediately
	revoke := httptest.NewRequest(http.MethodDelete, "/api/v4/users/"+carolID+"/hosts/h1", nil)
	revoke.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, revoke)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke=%d %s", rec.Code, rec.Body.String())
	}
	denied = httptest.NewRequest(http.MethodGet, "/api/v4/hosts/h1", nil)
	denied.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, denied)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("after revoke member host=%d want 403", rec.Code)
	}
}
