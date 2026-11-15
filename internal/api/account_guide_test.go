package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

func guideCaller(t *testing.T) func(user, method, body string) (int, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	handler := NewAccountHandler(&auth.Service{}, nil, nil, settings.NewService(memorySettings{}), nil, nil, nil)
	return func(user, method, body string) (int, map[string]any) {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: user, Username: user, Role: "member"})
			c.Next()
		})
		RegisterAccountRoutes(group, handler)
		record := httptest.NewRecorder()
		request := httptest.NewRequest(method, "/api/v8/account/guide", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(record, request)
		out := map[string]any{}
		_ = json.Unmarshal(record.Body.Bytes(), &out)
		return record.Code, out
	}
}

func TestGuideKeepsProgressPerPerson(t *testing.T) {
	call := guideCaller(t)
	if code, out := call("alice", http.MethodGet, ""); code != 200 || out["newcomer"] != true || out["tourDone"] != false {
		t.Fatalf("first visit: %d %v", code, out)
	}
	if code, out := call("alice", http.MethodPut, `{"tourDone":true,"done":["host","bogus","host","palette"]}`); code != 200 {
		t.Fatalf("save: %d %v", code, out)
	}
	code, out := call("alice", http.MethodGet, "")
	if code != 200 || out["newcomer"] != true || out["tourDone"] != true {
		t.Fatalf("after the tour: %d %v", code, out)
	}
	done, _ := out["done"].([]any)
	if len(done) != 2 || done[0] != "host" || done[1] != "palette" {
		t.Fatalf("steps: %v (unknown dropped, repeats merged)", done)
	}
	// Steps are only added: a later save without them keeps them, and the
	// hide flag changes alone.
	if code, out := call("alice", http.MethodPut, `{"dismissed":true}`); code != 200 || out["dismissed"] != true || out["tourDone"] != true || len(out["done"].([]any)) != 2 {
		t.Fatalf("dismiss: %d %v", code, out)
	}
	if code, out := call("bob", http.MethodGet, ""); code != 200 || out["newcomer"] != true || len(out["done"].([]any)) != 0 {
		t.Fatalf("another person sees alice's progress: %d %v", code, out)
	}
	// A step marked before the guide was ever read keeps a new account new.
	if code, out := call("carol", http.MethodPut, `{"done":["host"]}`); code != 200 || out["newcomer"] != true {
		t.Fatalf("first contact by a step: %d %v", code, out)
	}
	if code, _ := call("alice", http.MethodPut, `{"done":"host"}`); code != http.StatusBadRequest {
		t.Fatalf("malformed: %d", code)
	}
	many := `{"done":[` + strings.TrimSuffix(strings.Repeat(`"host",`, 40), ",") + `]}`
	if code, _ := call("alice", http.MethodPut, many); code != http.StatusBadRequest {
		t.Fatalf("oversized: %d", code)
	}
}
