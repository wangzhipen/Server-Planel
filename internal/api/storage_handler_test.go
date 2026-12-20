package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/hoststorage"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func storageRouter(role string, service *hoststorage.Service) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		if role != "" {
			c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: role})
		}
	})
	RegisterStorageRoutes(group, NewStorageHandler(service, nil))
	return router
}

func storageCall(router *gin.Engine, method, path, body string) (int, map[string]any) {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	var payload map[string]any
	_ = json.Unmarshal(response.Body.Bytes(), &payload)
	return response.Code, payload
}

func TestStorageRoutesAreForAdmins(t *testing.T) {
	ran := false
	service := &hoststorage.Service{Run: func(context.Context, hosts.User, string, string, time.Duration) (string, int, error) {
		ran = true
		return "", 0, nil
	}}
	if code, _ := storageCall(storageRouter("member", service), http.MethodGet, "/api/v8/hosts/h1/storage", ""); code != http.StatusForbidden {
		t.Fatalf("member read: %d", code)
	}
	if code, _ := storageCall(storageRouter("member", service), http.MethodPost, "/api/v8/hosts/h1/storage/format", `{"device":"vdb","fstype":"ext4","confirm":"vdb"}`); code != http.StatusForbidden {
		t.Fatalf("member format: %d", code)
	}
	if code, _ := storageCall(storageRouter("", service), http.MethodGet, "/api/v8/hosts/h1/storage", ""); code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", code)
	}
	if code, _ := storageCall(storageRouter("admin", nil), http.MethodGet, "/api/v8/hosts/h1/storage", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("no service: %d", code)
	}
	if ran {
		t.Fatal("nothing should run on the host")
	}
}

func TestStorageErrorsMapToStatus(t *testing.T) {
	service := &hoststorage.Service{
		Run: func(_ context.Context, _ hosts.User, _ string, script string, _ time.Duration) (string, int, error) {
			return "__LSBLK__\nNAME=\"vdb\" KNAME=\"vdb\" PKNAME=\"\" TYPE=\"disk\" SIZE=\"100\" FSTYPE=\"\" MOUNTPOINT=\"\" UUID=\"\" LABEL=\"\" MODEL=\"\" ROTA=\"1\" RO=\"0\"\n__END__\n", 0, nil
		},
		OS: func(hosts.User, string) (string, error) { return "Ubuntu", nil },
	}
	router := storageRouter("admin", service)
	if code, _ := storageCall(router, http.MethodPost, "/api/v8/hosts/h1/storage/format", `{bad`); code != http.StatusBadRequest {
		t.Fatalf("bad body: %d", code)
	}
	code, payload := storageCall(router, http.MethodPost, "/api/v8/hosts/h1/storage/format", `{"device":"vdb","fstype":"ext4","confirm":"vdc"}`)
	if code != http.StatusBadRequest || !strings.Contains(payload["message"].(string), "请输入设备名 vdb") {
		t.Fatalf("wrong confirm: %d %v", code, payload)
	}
	code, payload = storageCall(router, http.MethodPost, "/api/v8/hosts/h1/storage/format", `{"device":"vdb","fstype":"xfs","confirm":"vdb"}`)
	if code != http.StatusConflict || !strings.Contains(payload["message"].(string), "xfsprogs") {
		t.Fatalf("missing tool: %d %v", code, payload)
	}
	if code, _ := storageCall(router, http.MethodPut, "/api/v8/hosts/h1/storage/swappiness", `{}`); code != http.StatusBadRequest {
		t.Fatalf("swappiness without a value: %d", code)
	}
	windows := &hoststorage.Service{Run: service.Run, OS: func(hosts.User, string) (string, error) { return "Windows Server 2022", nil }}
	if code, _ := storageCall(storageRouter("admin", windows), http.MethodPost, "/api/v8/hosts/h1/storage/grow", `{"mountpoint":"/"}`); code != http.StatusConflict {
		t.Fatalf("windows grow: %d", code)
	}
	denied := &hoststorage.Service{Run: service.Run, OS: func(hosts.User, string) (string, error) { return "", hosts.ErrDenied }}
	if code, _ := storageCall(storageRouter("admin", denied), http.MethodGet, "/api/v8/hosts/h1/storage", ""); code != http.StatusForbidden {
		t.Fatalf("denied: %d", code)
	}
}
