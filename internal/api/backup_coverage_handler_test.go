package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
)

func TestBackupCoverageRoutes(t *testing.T) {
	root := t.TempDir()
	service := backupcenter.NewService(backupcenter.NewMemoryRepository(filepath.Join(root, "storage")), filepath.Join(root, "storage"), []string{root}, nil)
	engine := newBackupTestEngine(service, "admin")

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v8/backups/coverage", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"items":[]`) {
		t.Fatalf("coverage %d %s", recorder.Code, recorder.Body.String())
	}

	// Without offsite storage the panel says so instead of changing anything.
	recorder = httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/backups/policies/p1/offsite", strings.NewReader(`{"targetId":"t1"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(recorder, request)
	if recorder.Code == http.StatusOK {
		t.Fatalf("added without offsite storage: %s", recorder.Body.String())
	}

	service.Offsite = &backupcenter.Offsite{Center: service, Store: backupcenter.NewMemoryOffsiteStore()}
	for _, body := range []string{`{}`, `not json`} {
		recorder = httptest.NewRecorder()
		request = httptest.NewRequest(http.MethodPost, "/api/v8/backups/policies/p1/offsite", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("body %q: %d %s", body, recorder.Code, recorder.Body.String())
		}
	}
	// A member cannot change a target.
	member := newBackupTestEngine(service, "user")
	recorder = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/api/v8/backups/policies/p1/offsite", strings.NewReader(`{"targetId":"t1"}`))
	request.Header.Set("Content-Type", "application/json")
	member.ServeHTTP(recorder, request)
	if recorder.Code == http.StatusOK {
		t.Fatalf("member changed a target: %s", recorder.Body.String())
	}
}

func TestBackupMigrateRoutesRefuseBadInput(t *testing.T) {
	root := t.TempDir()
	service := backupcenter.NewService(backupcenter.NewMemoryRepository(filepath.Join(root, "storage")), filepath.Join(root, "storage"), []string{root}, nil)
	engine := newBackupTestEngine(service, "admin")
	post := func(engine http.Handler, path, body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(recorder, request)
		return recorder
	}
	for _, body := range []string{`not json`, `{"sourceHostId":"h1","targetHostId":"h1"}`, `{"sourceHostId":"","targetHostId":"h2"}`} {
		if got := post(engine, "/api/v8/backups/migrate/plan", body); got.Code != http.StatusBadRequest {
			t.Fatalf("plan %s: %d %s", body, got.Code, got.Body.String())
		}
	}
	if got := post(engine, "/api/v8/backups/migrate/plan", `{"sourceHostId":"h1","targetHostId":"h2"}`); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"canStart":false`) {
		t.Fatalf("plan %d %s", got.Code, got.Body.String())
	}
	if got := post(engine, "/api/v8/backups/artifacts/a1/migrate", `{}`); got.Code != http.StatusBadRequest {
		t.Fatalf("migrate without host: %d", got.Code)
	}
	if got := post(engine, "/api/v8/backups/artifacts/missing/migrate", `{"targetHostId":"h2"}`); got.Code == http.StatusOK {
		t.Fatalf("migrated a missing backup: %s", got.Body.String())
	}
	viewer := newBackupTestEngine(service, "viewer")
	if got := post(viewer, "/api/v8/backups/migrate/plan", `{"sourceHostId":"h1","targetHostId":"h2"}`); got.Code == http.StatusOK {
		t.Fatalf("viewer planned a move: %s", got.Body.String())
	}
}
