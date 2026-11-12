package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostapps"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func hostAppsRouter(role string, service *hostapps.Service) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		if role != "" {
			c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: role})
		}
	})
	RegisterHostAppsRoutes(group, &HostAppsHandler{Service: service})
	return router
}

func hostAppsService(t *testing.T, output string, ran *[]string) *hostapps.Service {
	return &hostapps.Service{Run: func(_ context.Context, _ hosts.User, _ string, script string, _ time.Duration) (string, int, error) {
		*ran = append(*ran, script)
		return output, 0, nil
	}}
}

func TestHostAppsRoutesAreForAdmins(t *testing.T) {
	var ran []string
	service := hostAppsService(t, "", &ran)
	for _, call := range [][3]string{
		{http.MethodGet, "/api/v8/hosts/h1/managed-apps", ""},
		{http.MethodPost, "/api/v8/hosts/h1/managed-apps", `{"name":"shop","kind":"command","dir":"/opt/shop","command":"./run"}`},
		{http.MethodPost, "/api/v8/hosts/h1/managed-apps/shop/control", `{"action":"stop"}`},
		{http.MethodGet, "/api/v8/hosts/h1/managed-apps/shop/env", ""},
	} {
		if code, _ := storageCall(hostAppsRouter("member", service), call[0], call[1], call[2]); code != http.StatusForbidden {
			t.Fatalf("member %s %s: %d", call[0], call[1], code)
		}
	}
	if code, _ := storageCall(hostAppsRouter("", service), http.MethodGet, "/api/v8/hosts/h1/managed-apps", ""); code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", code)
	}
	if code, _ := storageCall(hostAppsRouter("admin", nil), http.MethodGet, "/api/v8/hosts/h1/managed-apps", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("no service: %d", code)
	}
	if len(ran) != 0 {
		t.Fatal("nothing should run on the host")
	}
}

func TestHostAppsRefusesBadInputBeforeTheHost(t *testing.T) {
	var ran []string
	router := hostAppsRouter("admin", hostAppsService(t, "", &ran))
	// Delete needs the app name typed.
	if code, body := storageCall(router, http.MethodPost, "/api/v8/hosts/h1/managed-apps/shop/delete", `{"confirm":"shp"}`); code != http.StatusBadRequest || body["message"] != "请输入应用名称确认" {
		t.Fatalf("delete confirm: %d %v", code, body)
	}
	// Invalid spec and unknown action are 400s.
	if code, _ := storageCall(router, http.MethodPost, "/api/v8/hosts/h1/managed-apps", `{"name":"Shop!","kind":"java","dir":"/opt/shop","entry":"a.jar"}`); code != http.StatusBadRequest {
		t.Fatalf("bad name: %d", code)
	}
	if code, _ := storageCall(router, http.MethodPost, "/api/v8/hosts/h1/managed-apps/shop/control", `{"action":"kill"}`); code != http.StatusBadRequest {
		t.Fatalf("bad action: %d", code)
	}
	if code, _ := storageCall(router, http.MethodPost, "/api/v8/hosts/h1/managed-apps-inspect", `{"dir":"opt"}`); code != http.StatusBadRequest {
		t.Fatalf("relative inspect: %d", code)
	}
	if len(ran) != 0 {
		t.Fatalf("ran %d scripts", len(ran))
	}
}

func TestHostAppsMapsHostAnswers(t *testing.T) {
	cases := []struct {
		output string
		code   int
		text   string
	}{
		{"echo\n__NOTFOUND__ 应用不存在\n", http.StatusNotFound, "应用不存在"},
		{"\n__UNSUPPORTED__ 这台主机没有使用 systemd，无法托管为服务\n", http.StatusConflict, "systemd"},
		{"\n__FAILED__ boom\n", http.StatusUnprocessableEntity, "boom"},
		{"half", http.StatusUnprocessableEntity, "主机没有返回完整结果"},
	}
	for _, tc := range cases {
		var ran []string
		router := hostAppsRouter("admin", hostAppsService(t, tc.output, &ran))
		code, body := storageCall(router, http.MethodPost, "/api/v8/hosts/h1/managed-apps/shop/control", `{"action":"restart"}`)
		message, _ := body["message"].(string)
		if code != tc.code || !strings.Contains(message, tc.text) || strings.Contains(message, "host refused the change") {
			t.Fatalf("%q: %d %q", tc.output, code, message)
		}
	}
	// Update takes the name from the path, not the body.
	var ran []string
	router := hostAppsRouter("admin", hostAppsService(t, "\n__FAILED__ x\n", &ran))
	storageCall(router, http.MethodPut, "/api/v8/hosts/h1/managed-apps/shop", `{"name":"other","kind":"command","dir":"/opt/shop","command":"./run"}`)
	if len(ran) != 1 || !strings.Contains(ran[0], "sp-app-shop.service") || strings.Contains(ran[0], "sp-app-other") {
		t.Fatalf("update script names the wrong unit")
	}
}
