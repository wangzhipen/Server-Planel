package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/hostsoft"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
	"github.com/gin-gonic/gin"
)

// fakeNginxHost answers the scripts a config save and a trial run.
type fakeNginxHost struct {
	mu       sync.Mutex
	applies  bool
	restored int
	scripts  []string
}

func (f *fakeNginxHost) run(_ context.Context, _ hosts.User, _ string, script string, _ time.Duration) (string, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scripts = append(f.scripts, script)
	switch {
	case strings.Contains(script, "echo __END__"):
		return "P /etc/nginx/nginx.conf\n__END__\n", 0, nil
	case strings.Contains(script, "printf 'SAVED"):
		return "SAVED /b/0\n", 0, nil
	case strings.Contains(script, "--state=active"):
		return "UP\n", 0, nil
	case strings.Contains(script, ".sp-bak-$(date"):
		return "BACKUP /etc/nginx/nginx.conf.sp-bak-20261117000000\n", 0, nil
	case strings.Contains(script, "the saved copy is gone"):
		f.restored++
		return "", 0, nil
	case strings.Contains(script, "__APPLY__"):
		if f.applies {
			return "syntax ok\n__APPLY__\n__APPLIED__ 0\n", 0, nil
		}
		return "syntax ok\n__APPLY__\nreload failed\n__APPLIED__ 1\n", 0, nil
	}
	return "", 0, nil
}

type fakeFiles struct{}

func (fakeFiles) Read(context.Context, hosts.User, string, string) ([]byte, bool, error) {
	return []byte("old"), true, nil
}
func (fakeFiles) Write(context.Context, hosts.User, string, string, []byte) error { return nil }

func trialHandlerCall(t *testing.T, host *fakeNginxHost) (func(body string) (int, map[string]any), *trial.Service) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	soft := &hostsoft.Service{Run: host.run, Files: fakeFiles{}}
	registry := &trial.Registry{}
	for _, kind := range (hostsoft.TrialKinds{Service: soft, User: hosts.User{ID: "trial", Role: "admin"}}).All() {
		registry.Register(kind)
	}
	trials := &trial.Service{Store: &trial.MemoryStore{}, Registry: registry}
	handler := NewHostSoftHandler(soft, nil)
	handler.SetTrials(trials)
	return func(body string) (int, map[string]any) {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "admin-1", Username: "admin", Role: "admin"})
			c.Next()
		})
		RegisterHostSoftRoutes(group, handler)
		record := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPut, "/api/v8/hosts/h1/software/configs/nginx", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(record, request)
		out := map[string]any{}
		_ = json.Unmarshal(record.Body.Bytes(), &out)
		return record.Code, out
	}, trials
}

func TestConfigSaveOnTrial(t *testing.T) {
	host := &fakeNginxHost{applies: true}
	call, trials := trialHandlerCall(t, host)
	code, out := call(`{"content":"new","apply":true,"trial":{"minutes":10}}`)
	opened, _ := out["trial"].(map[string]any)
	if code != 200 || opened == nil || opened["state"] != "watching" || opened["label"] != "Nginx" {
		t.Fatalf("save on trial: %d %v", code, out)
	}
	list, _ := trials.List(context.Background(), trial.Filter{Open: true})
	if len(list) != 1 || len(list[0].Spec.Signals) != 1 || list[0].Spec.Signals[0].Name != "active:nginx.service" {
		t.Fatalf("watching %+v", list)
	}
	// The object is on trial: another save waits for keep or revert.
	if code, out := call(`{"content":"newer","apply":true}`); code != http.StatusConflict {
		t.Fatalf("second save: %d %v", code, out)
	}
	if _, err := trials.Keep(context.Background(), list[0].ID, "admin-1"); err != nil {
		t.Fatal(err)
	}
	if code, _ := call(`{"content":"newer","apply":true}`); code != 200 {
		t.Fatalf("after keep: %d", code)
	}
}

func TestConfigSaveThatFailsToApplyIsRevertedAtOnce(t *testing.T) {
	host := &fakeNginxHost{applies: false}
	call, _ := trialHandlerCall(t, host)
	code, out := call(`{"content":"new","apply":true,"trial":{"minutes":10}}`)
	opened, _ := out["trial"].(map[string]any)
	if code != 200 || opened == nil || opened["state"] != "reverted" || host.restored != 1 {
		t.Fatalf("failed apply: %d %v restored=%d", code, out, host.restored)
	}
}

func TestTrialNeedsTheChangeToTakeEffect(t *testing.T) {
	host := &fakeNginxHost{applies: true}
	call, trials := trialHandlerCall(t, host)
	if code, out := call(`{"content":"new","apply":false,"trial":{"minutes":10}}`); code != http.StatusBadRequest {
		t.Fatalf("trial without apply: %d %v", code, out)
	}
	if list, _ := trials.List(context.Background(), trial.Filter{}); len(list) != 0 {
		t.Fatalf("a refused save left a trial: %+v", list)
	}
}
