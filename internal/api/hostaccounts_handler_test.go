package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostaccounts"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func hostAccountsRouter(role string, platform string, output string, ran *[]string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		if role != "" {
			c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: role})
		}
	})
	RegisterHostAccountRoutes(group, &HostAccountsHandler{For: func(hosts.User) *hostaccounts.Service {
		return &hostaccounts.Service{
			Platform: func(_ context.Context, hostID string) (string, error) {
				if hostID == "missing" {
					return "", hosts.ErrHostNotFound
				}
				return platform, nil
			},
			Runner: func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
				*ran = append(*ran, script)
				return output, 0, nil
			},
		}
	}})
	return router
}

func TestHostAccountRoutes(t *testing.T) {
	var ran []string
	member := hostAccountsRouter("member", "linux", "", &ran)
	for _, call := range [][3]string{
		{http.MethodGet, "/api/v8/hosts/h1/system-users", ""},
		{http.MethodPost, "/api/v8/hosts/h1/system-users", `{"name":"alice","password":"Password-1"}`},
		{http.MethodPost, "/api/v8/hosts/h1/ftp/setup", ""},
		{http.MethodPost, "/api/v8/hosts/h1/ftp/accounts/web/delete", ""},
	} {
		if code, _ := storageCall(member, call[0], call[1], call[2]); code != http.StatusForbidden {
			t.Fatalf("member %s %s: %d", call[0], call[1], code)
		}
	}
	if len(ran) != 0 {
		t.Fatal("a member's call reached the host")
	}
	admin := hostAccountsRouter("admin", "linux", "__OK__", &ran)
	if code, _ := storageCall(admin, http.MethodPost, "/api/v8/hosts/missing/system-users/alice/delete", ""); code != http.StatusNotFound {
		t.Fatalf("missing host: %d", code)
	}
	if code, body := storageCall(admin, http.MethodPost, "/api/v8/hosts/h1/system-users", `{"name":"root","password":"Password-1"}`); code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(body["message"]), "root") {
		t.Fatalf("root: %d %s", code, body)
	}
	if code, _ := storageCall(admin, http.MethodPost, "/api/v8/hosts/h1/system-users/alice/password", `{`); code != http.StatusBadRequest {
		t.Fatalf("bad body: %d", code)
	}
	if code, body := storageCall(admin, http.MethodPost, "/api/v8/hosts/h1/system-users/alice/delete", ""); code != http.StatusOK || len(ran) != 1 {
		t.Fatalf("delete: %d %s %d", code, body, len(ran))
	}
	windows := hostAccountsRouter("admin", "Windows Server 2022", "", &ran)
	if code, _ := storageCall(windows, http.MethodGet, "/api/v8/hosts/h1/ftp", ""); code != http.StatusBadRequest {
		t.Fatalf("windows: %d", code)
	}
	failing := hostAccountsRouter("admin", "linux", "__FAILED__ exists web\n", &ran)
	if code, body := storageCall(failing, http.MethodPost, "/api/v8/hosts/h1/ftp/accounts", `{"name":"web","password":"Password-1","directory":"/srv/www"}`); code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(body["message"]), "已存在") {
		t.Fatalf("exists: %d %s", code, body)
	}
}
