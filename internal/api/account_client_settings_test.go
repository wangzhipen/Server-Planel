package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

func clientSettingsServer(t *testing.T, store memorySettings, sealed bool) func(user, method, body string) (int, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	handler := NewAccountHandler(&auth.Service{}, nil, nil, settings.NewService(store), nil, nil, nil)
	if sealed {
		handler.SetClientSettingsSealer(
			func(value string) (string, error) { return "sealed:" + strings.ToUpper(value), nil },
			func(value string) (string, error) {
				if !strings.HasPrefix(value, "sealed:") {
					return "", errors.New("not sealed")
				}
				return strings.ToLower(strings.TrimPrefix(value, "sealed:")), nil
			},
		)
	}
	return func(user, method, body string) (int, map[string]any) {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: user, Username: user, Role: "member"})
			c.Next()
		})
		RegisterAccountRoutes(group, handler)
		record := httptest.NewRecorder()
		engine.ServeHTTP(record, httptest.NewRequest(method, "/api/v8/account/client-settings", strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(record.Body.Bytes(), &out)
		return record.Code, out
	}
}

func TestClientSettingsSyncIsSealedVersionedAndPerUser(t *testing.T) {
	store := memorySettings{}
	call := clientSettingsServer(t, store, true)
	if code, out := call("alice", http.MethodGet, ""); code != 200 || out["stored"] != false || out["version"] != float64(0) {
		t.Fatalf("empty: %d %v", code, out)
	}
	if code, out := call("alice", http.MethodPut, `{"baseVersion":0,"device":"laptop","data":{"theme":"dark"}}`); code != 200 || out["version"] != float64(1) {
		t.Fatalf("first save: %d %v", code, out)
	}
	if raw := store[clientSettingsPrefix+"alice"]; strings.Contains(raw, `"theme"`) || !strings.Contains(raw, "sealed:") {
		t.Fatalf("stored in the clear: %s", raw)
	}
	code, out := call("alice", http.MethodGet, "")
	if code != 200 || out["device"] != "laptop" || out["data"].(map[string]any)["theme"] != "dark" {
		t.Fatalf("read back: %d %v", code, out)
	}
	if code, out := call("bob", http.MethodGet, ""); code != 200 || out["stored"] != false {
		t.Fatalf("bob sees alice's: %d %v", code, out)
	}
	// Another computer saving from the old version is told, and shown what is there.
	code, out = call("alice", http.MethodPut, `{"baseVersion":0,"device":"desk","data":{"theme":"light"}}`)
	if code != http.StatusConflict || out["version"] != float64(1) || out["device"] != "laptop" {
		t.Fatalf("stale save: %d %v", code, out)
	}
	if code, _ := call("alice", http.MethodDelete, ""); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if code, out := call("alice", http.MethodGet, ""); out["stored"] != false || out["version"] != float64(2) || code != 200 {
		t.Fatalf("after delete: %d %v", code, out)
	}
	if code, _ := call("alice", http.MethodPut, `{"baseVersion":1,"device":"laptop","data":{"theme":"dark"}}`); code != http.StatusConflict {
		t.Fatalf("save over the removal: %d", code)
	}
}

func TestClientSettingsSyncRefusesBadInputAndPlainStorage(t *testing.T) {
	call := clientSettingsServer(t, memorySettings{}, true)
	for _, body := range []string{`{"baseVersion":0,"data":[1,2]}`, `{"baseVersion":0}`, `not json`, `{"baseVersion":0,"data":{"x":"` + strings.Repeat("a", clientSettingsLimit) + `"}}`} {
		if code, _ := call("alice", http.MethodPut, body); code != http.StatusBadRequest {
			t.Errorf("%.40s: %d", body, code)
		}
	}
	plain := clientSettingsServer(t, memorySettings{}, false)
	if code, _ := plain("alice", http.MethodPut, `{"baseVersion":0,"data":{}}`); code != http.StatusServiceUnavailable {
		t.Fatalf("without sealing: %d", code)
	}
	broken := memorySettings{clientSettingsPrefix + "alice": `{"version":3,"sealed":"garbage"}`}
	if code, _ := clientSettingsServer(t, broken, true)("alice", http.MethodGet, ""); code != http.StatusInternalServerError {
		t.Fatalf("unreadable copy: %d", code)
	}
}
