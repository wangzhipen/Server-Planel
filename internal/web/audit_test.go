package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
)

type webAuditStore struct{ events []audit.Event }

func (s *webAuditStore) Record(_ context.Context, event audit.Event) error {
	s.events = append(s.events, event)
	return nil
}

func (s *webAuditStore) List(_ context.Context, filter audit.Filter) ([]audit.Event, error) {
	result := make([]audit.Event, 0, len(s.events))
	for _, event := range s.events {
		if filter.UserID != "" && event.UserID != filter.UserID {
			continue
		}
		if filter.HostID != "" && event.HostID != filter.HostID {
			continue
		}
		if filter.Action != "" && event.Action != filter.Action {
			continue
		}
		if filter.Outcome != "" && event.Outcome != filter.Outcome {
			continue
		}
		result = append(result, event)
	}
	if filter.Offset >= len(result) {
		return []audit.Event{}, nil
	}
	if filter.Offset > 0 {
		result = result[filter.Offset:]
	}
	if filter.Limit > 0 && len(result) > filter.Limit {
		result = result[:filter.Limit]
	}
	return result, nil
}

func TestAuditAPIScopesMembersAndListsEvents(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	auditStore := &webAuditStore{events: []audit.Event{
		{ID: "a1", UserID: "admin", Username: "admin", Role: "admin", Action: "host.update", HostID: "linux", Outcome: "success"},
		{ID: "a2", UserID: "member", Username: "member", Role: "member", Action: "host.operation", HostID: "windows", Outcome: "failed"},
	}}
	services := Services{
		Auth:      auth.NewService(store, time.Hour),
		Hosts:     hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "linux", Enabled: true}, hosts.Host{ID: "windows", Enabled: true}), map[string][]string{"member": {"windows"}}),
		Audit:     audit.NewService(auditStore),
		StaticDir: filepath.Join("web", "static"),
	}
	server := NewServer(services)
	adminSession, _, err := services.Auth.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v4/audit?limit=10", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminSession.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "a1") || !strings.Contains(response.Body.String(), "a2") {
		t.Fatalf("admin audit response = %d %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"hasMore":false`) {
		t.Fatalf("audit response must include pagination metadata: %s", response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v4/audit?limit=1&offset=1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "a1") || !strings.Contains(response.Body.String(), "a2") {
		t.Fatalf("offset audit response = %d %s", response.Code, response.Body.String())
	}
	memberSession, _, err := services.Auth.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v4/audit?limit=10", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "a2") || strings.Contains(response.Body.String(), "a1") {
		t.Fatalf("member audit response = %d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v4/audit?hostId=linux", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("member unauthorized host audit response = %d %s", response.Code, response.Body.String())
	}
}

func TestAuditPageUsesProductionGoRuntime(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	services := Services{
		Auth:      auth.NewService(store, time.Hour),
		Hosts:     hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "Host 1", Enabled: true}), nil),
		Audit:     audit.NewService(&webAuditStore{}),
		StaticDir: filepath.Join("web", "static"),
	}
	session, _, err := services.Auth.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/audit", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "data-v4-audit") || !strings.Contains(response.Body.String(), "/static/js/audit-runtime.js") || strings.Contains(response.Body.String(), "Go audit data source is pending") {
		t.Fatalf("audit page = %d %s", response.Code, response.Body.String())
	}
}

func TestHostMutationRecordsSecretFreeAuditEvent(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	repository := hosts.NewMemoryRepository()
	auditStore := &webAuditStore{}
	services := Services{
		Auth:        auth.NewService(store, time.Hour),
		Hosts:       hosts.NewAccessResolver(repository, nil),
		HostManager: hosts.NewService(repository),
		Audit:       audit.NewService(auditStore),
		StaticDir:   filepath.Join("web", "static"),
	}
	session, _, err := services.Auth.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v4/hosts", strings.NewReader(`{"id":"linux","name":"Linux","address":"192.0.2.10","connectionMode":"agent"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("host create response = %d %s", response.Code, response.Body.String())
	}
	if len(auditStore.events) != 1 || auditStore.events[0].Action != "host.create" || auditStore.events[0].Outcome != "success" || strings.Contains(auditStore.events[0].Message, "password") {
		t.Fatalf("host audit events = %#v", auditStore.events)
	}
}

func TestTransferMutationsRecordSecretFreeAuditEvents(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	auditStore := &webAuditStore{}
	services := Services{
		Auth:      auth.NewService(store, time.Hour),
		Hosts:     hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "source", Enabled: true}, hosts.Host{ID: "destination", Enabled: true}), nil),
		Transfers: transfer.New(nil),
		Audit:     audit.NewService(auditStore),
		StaticDir: filepath.Join("web", "static"),
	}
	session, _, err := services.Auth.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	create := httptest.NewRequest(http.MethodPost, "/api/v4/transfers", strings.NewReader(`{"sourceHostID":"source","destinationHostID":"destination","sourcePath":"/private/password.txt","destinationPath":"/tmp/result"}`))
	create.Header.Set("Content-Type", "application/json")
	create.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server := NewServer(services)
	server.ServeHTTP(response, create)
	if response.Code != http.StatusOK || len(auditStore.events) != 1 || auditStore.events[0].Action != "transfer.create" {
		t.Fatalf("transfer create=%d events=%#v", response.Code, auditStore.events)
	}
	if strings.Contains(auditStore.events[0].Target, "password") || strings.Contains(auditStore.events[0].Message, "password") {
		t.Fatalf("transfer audit leaked a path: %#v", auditStore.events[0])
	}
	created, err := services.Transfers.List(context.Background(), "admin", "")
	if err != nil || len(created) != 1 {
		t.Fatalf("created transfers=%#v err=%v", created, err)
	}
	cancel := httptest.NewRequest(http.MethodPost, "/api/v4/transfers/"+created[0].ID+"/cancel", nil)
	cancel.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, cancel)
	if response.Code != http.StatusOK || len(auditStore.events) != 2 || auditStore.events[1].Action != "transfer.cancel" {
		t.Fatalf("transfer cancel=%d events=%#v", response.Code, auditStore.events)
	}
}
