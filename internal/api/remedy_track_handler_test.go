package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/autopilot"
	"github.com/dapenginfo/server-panel-v4/internal/remedy"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type jsonSettings struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (s *jsonSettings) GetJSON(_ context.Context, key string, target any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, ok := s.data[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(body, target)
}

func (s *jsonSettings) SetJSON(_ context.Context, key string, value any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if s.data == nil {
		s.data = map[string][]byte{}
	}
	s.data[key] = body
	return nil
}

func remedyCaller(t *testing.T) (func(role, method, path, body string) (int, map[string]any), *autopilot.Service) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	pilot := &autopilot.Service{Store: &jsonSettings{}}
	remedies := &remedy.Service{Record: remedy.NewMemoryTrackStore(), Autonomy: pilot.Autonomy, SetMode: pilot.SetCategory}
	handler := &AutopilotHandler{Autopilot: pilot, Remedies: remedies}
	return func(role, method, path, body string) (int, map[string]any) {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "u-" + role, Username: role, Role: role})
			c.Next()
		})
		RegisterRemedyTrackRoutes(group, handler)
		record := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(record, request)
		out := map[string]any{}
		_ = json.Unmarshal(record.Body.Bytes(), &out)
		return record.Code, out
	}, pilot
}

func TestRemedyTrackIsForAdministratorsOnly(t *testing.T) {
	call, _ := remedyCaller(t)
	for _, request := range [][2]string{{http.MethodGet, "/api/v8/ai/remedy/track"}, {http.MethodPost, "/api/v8/ai/remedy/ladder"}} {
		if code, _ := call("member", request[0], request[1], `{"category":"disk_cleanup","to":"auto"}`); code != http.StatusForbidden {
			t.Fatalf("member %s %s: %d", request[0], request[1], code)
		}
	}
	code, out := call("admin", http.MethodGet, "/api/v8/ai/remedy/track", "")
	if code != http.StatusOK || len(out["categories"].([]any)) != len(remedy.Categories) {
		t.Fatalf("admin track: %d %v", code, out)
	}
}

func TestRemedyLadderStepsAndRefusesBadChanges(t *testing.T) {
	call, pilot := remedyCaller(t)
	if code, _ := call("admin", http.MethodPost, "/api/v8/ai/remedy/ladder", `{"category":"format_disks","to":"auto"}`); code != http.StatusBadRequest {
		t.Fatalf("unknown category: %d", code)
	}
	if code, _ := call("admin", http.MethodPost, "/api/v8/ai/remedy/ladder", `{"category":"disk_cleanup","to":"everything"}`); code != http.StatusBadRequest {
		t.Fatalf("unknown mode: %d", code)
	}
	code, out := call("admin", http.MethodPost, "/api/v8/ai/remedy/ladder", `{"category":"disk_cleanup","to":"auto","hosts":["h2","h1"]}`)
	if code != http.StatusOK {
		t.Fatalf("step: %d %v", code, out)
	}
	settings := pilot.Settings(context.Background())
	if settings.Autonomy.Actions["disk_cleanup"] != "auto" || strings.Join(settings.Autonomy.HostsFor("disk_cleanup"), ",") != "h1,h2" || settings.Autonomy.Actions["memory_relief"] != "suggest" {
		t.Fatalf("settings %+v", settings.Autonomy)
	}
	code, out = call("admin", http.MethodGet, "/api/v8/ai/remedy/track?category=disk_cleanup", "")
	if code != http.StatusOK || len(out["ladder"].([]any)) != 1 {
		t.Fatalf("ladder record: %d %v", code, out)
	}
}
