package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/license"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

func TestLicenceRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	handler := NewSystemHandler(settings.NewService(memorySettings{}), nil, nil, nil, nil, nil, nil)
	handler.LicenseKeys = []ed25519.PublicKey{public}
	call := func(role, method, body string) (int, map[string]any) {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "u1", Username: "u1", Role: role})
			c.Next()
		})
		RegisterSystemRoutes(group, handler)
		record := httptest.NewRecorder()
		engine.ServeHTTP(record, httptest.NewRequest(method, "/api/v8/settings/license", strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(record.Body.Bytes(), &out)
		return record.Code, out
	}
	edition := func(out map[string]any) any { return out["license"].(map[string]any)["edition"] }
	if code, out := call("admin", http.MethodGet, ""); code != 200 || edition(out) != "free" {
		t.Fatalf("%d %v", code, out)
	}
	if code, _ := call("member", http.MethodGet, ""); code != http.StatusForbidden {
		t.Fatalf("member read the licence: %d", code)
	}
	text, err := license.Sign(license.Signed{Version: 1, ID: "L-9", Licensee: "Example", Edition: "enterprise", IssuedAt: time.Now().Add(-time.Minute)}, private)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	if code, out := call("member", http.MethodPut, string(body)); code != http.StatusForbidden {
		t.Fatalf("member installed a licence: %d %v", code, out)
	}
	if code, out := call("admin", http.MethodPut, `{"text":"SPL1.nonsense.sig"}`); code != http.StatusBadRequest {
		t.Fatalf("bad file: %d %v", code, out)
	}
	if code, out := call("admin", http.MethodPut, string(body)); code != 200 || edition(out) != "enterprise" || out["license"].(map[string]any)["licensee"] != "Example" {
		t.Fatalf("install: %d %v", code, out)
	}
	if code, out := call("admin", http.MethodGet, ""); code != 200 || out["license"].(map[string]any)["licensed"] != true {
		t.Fatalf("%d %v", code, out)
	}
	if code, out := call("admin", http.MethodDelete, ""); code != 200 || edition(out) != "free" {
		t.Fatalf("remove: %d %v", code, out)
	}
}
