package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

type webTaskStore struct {
	items map[string]taskcenter.Task
	logs  map[string][]taskcenter.Log
}

func (s *webTaskStore) Create(_ context.Context, item taskcenter.Task) (taskcenter.Task, error) {
	if s.items == nil {
		s.items = map[string]taskcenter.Task{}
	}
	s.items[item.ID] = item
	return item, nil
}
func (s *webTaskStore) Get(_ context.Context, id string) (taskcenter.Task, error) {
	item, ok := s.items[id]
	if !ok {
		return taskcenter.Task{}, taskcenter.ErrNotFound
	}
	return item, nil
}
func (s *webTaskStore) List(_ context.Context, filter taskcenter.Filter) ([]taskcenter.Task, int, error) {
	out := []taskcenter.Task{}
	for _, item := range s.items {
		if filter.UserID != "" && item.UserID != filter.UserID {
			continue
		}
		out = append(out, item)
	}
	return out, len(out), nil
}
func (s *webTaskStore) Transition(_ context.Context, id string, status taskcenter.Status, message string, now time.Time) (taskcenter.Task, error) {
	item, err := s.Get(context.Background(), id)
	if err != nil {
		return taskcenter.Task{}, err
	}
	item.Status = status
	item.Message = message
	item.UpdatedAt = now
	s.items[id] = item
	return item, nil
}
func (s *webTaskStore) AddLog(_ context.Context, id, stream, message string, now time.Time) error {
	s.logs[id] = append(s.logs[id], taskcenter.Log{Sequence: len(s.logs[id]) + 1, Stream: stream, Message: message, CreatedAt: now})
	return nil
}
func (s *webTaskStore) Logs(_ context.Context, id string, after, limit int) ([]taskcenter.Log, error) {
	return s.logs[id], nil
}

func TestTaskCenterAPIScopesMemberAndRejectsUnauthorizedHost(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	store.AddUser(auth.User{ID: "member-1", Username: "member", Role: "member", Password: "password", Enabled: true})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Enabled: true}, hosts.Host{ID: "host-2", Enabled: true}), map[string][]string{"member-1": {"host-1"}}), TaskCenter: taskcenter.NewService(&webTaskStore{}), StaticDir: "web/static"}
	adminSession, _, err := services.Auth.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	memberSession, _, err := services.Auth.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v4/tasks", strings.NewReader(`{"source":"batch","hostId":"host-1","name":"batch check"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminSession.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("create=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v4/tasks", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "batch check") {
		t.Fatalf("member task list=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v4/tasks?hostId=host-2", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("unauthorized host=%d %s", response.Code, response.Body.String())
	}
}
