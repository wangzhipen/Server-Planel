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
