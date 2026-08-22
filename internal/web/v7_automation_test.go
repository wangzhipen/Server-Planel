package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/automation"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

type failingAutomationTaskStore struct {
	webTaskStore
}

func (s *failingAutomationTaskStore) Transition(ctx context.Context, id string, status taskcenter.Status, message string, now time.Time) (taskcenter.Task, error) {
	if status == taskcenter.Failed || status == taskcenter.Success {
		return taskcenter.Task{}, errors.New("terminal transition unavailable")
	}
	return s.webTaskStore.Transition(ctx, id, status, message, now)
}

func TestV7AutomationRunFailsWhenTaskTerminalStateCannotPersist(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	authService := auth.NewService(users, time.Hour)
	session, _, err := authService.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	automationService := automation.NewService(automation.NewMemoryStore())
	workflow, err := automationService.Create(context.Background(), automation.Workflow{
		Name:    "terminal persistence failure",
		Trigger: "manual",
		Enabled: true,
		Actions: []automation.Action{{Type: "health_check", HostID: "host-1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	taskStore := &failingAutomationTaskStore{}
	server := NewServer(Services{
		Auth:       authService,
		Automation: automationService,
		TaskCenter: taskcenter.NewService(taskStore),
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v7/automation/"+workflow.ID+"/run", strings.NewReader(`{}`))
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("terminal transition failure status=%d body=%s", response.Code, response.Body.String())
	}
	for _, item := range taskStore.items {
		if item.Status != taskcenter.Running {
			t.Fatalf("task was unexpectedly advanced after persistence failure: %s", item.Status)
		}
	}
}
