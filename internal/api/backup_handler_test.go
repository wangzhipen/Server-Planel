package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func newBackupTestEngine(service *backupcenter.Service, role string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", v8server.Principal{ID: "test-user", Role: role})
		c.Next()
	})
	RegisterBackupRoutes(engine.Group("/api/v8"), NewBackupHandler(service))
	return engine
}

func TestBackupHandlerRunsPreflightAndCreatesArtifact(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "config"), []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	service := backupcenter.NewService(backupcenter.NewMemoryRepository(filepath.Join(root, "storage")), filepath.Join(root, "storage"), []string{root}, nil)
	engine := newBackupTestEngine(service, "admin")

	preflightBody := `{"source":{"id":"files-1","kind":"files","name":"files","path":"` + filepath.ToSlash(source) + `"},"storageId":"local"}`
	preflight := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/backups/preflight", strings.NewReader(preflightBody))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(preflight, request)
	if preflight.Code != http.StatusOK || !strings.Contains(preflight.Body.String(), `"status":"PASS"`) {
		t.Fatalf("preflight status=%d body=%s", preflight.Code, preflight.Body.String())
	}

	planned := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/api/v8/backups/plans", strings.NewReader(preflightBody))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(planned, request)
	if planned.Code != http.StatusOK || !strings.Contains(planned.Body.String(), `"canExecute":true`) {
		t.Fatalf("plan status=%d body=%s", planned.Code, planned.Body.String())
	}
	var planResult struct {
		Plan struct {
			ID string `json:"id"`
		} `json:"plan"`
	}
	if err := json.Unmarshal(planned.Body.Bytes(), &planResult); err != nil || planResult.Plan.ID == "" {
		t.Fatalf("planned response=%s err=%v", planned.Body.String(), err)
	}

	createBody := `{"source":{"id":"files-1","kind":"files","name":"files","path":"` + filepath.ToSlash(source) + `"},"planId":"` + planResult.Plan.ID + `","storageId":"local","confirm":true,"idempotencyKey":"request-1"}`
	created := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/api/v8/backups/artifacts", strings.NewReader(createBody))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(created, request)
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"success":true`) {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var result struct {
		Artifact struct {
			ID string `json:"id"`
		} `json:"artifact"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil || result.Artifact.ID == "" {
		t.Fatalf("created response=%s err=%v", created.Body.String(), err)
	}
	verified := httptest.NewRecorder()
	engine.ServeHTTP(verified, httptest.NewRequest(http.MethodPost, "/api/v8/backups/artifacts/"+result.Artifact.ID+"/verify", nil))
	if verified.Code != http.StatusOK || !strings.Contains(verified.Body.String(), `"verified"`) {
		t.Fatalf("verify status=%d body=%s", verified.Code, verified.Body.String())
	}
	downloaded := httptest.NewRecorder()
	engine.ServeHTTP(downloaded, httptest.NewRequest(http.MethodGet, "/api/v8/backups/artifacts/"+result.Artifact.ID+"/download", nil))
	if downloaded.Code != http.StatusOK || downloaded.Header().Get("Content-Type") != "application/zip" || !strings.HasPrefix(downloaded.Body.String(), "PK") {
		t.Fatalf("download status=%d content-type=%q bytes=%d", downloaded.Code, downloaded.Header().Get("Content-Type"), downloaded.Body.Len())
	}
}

func TestBackupHandlerBlocksUnsafePreflightAndMemberMutation(t *testing.T) {
	root := t.TempDir()
	service := backupcenter.NewService(backupcenter.NewMemoryRepository(filepath.Join(root, "storage")), filepath.Join(root, "storage"), []string{root}, nil)
	engine := newBackupTestEngine(service, "admin")
	body := `{"source":{"id":"bad","kind":"files","name":"files","path":"` + filepath.ToSlash(filepath.Join(root, "..", "outside")) + `"},"storageId":"local"}`
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/backups/preflight", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(record, request)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"success":false`) || !strings.Contains(record.Body.String(), `"status":"BLOCKED"`) {
		t.Fatalf("unsafe preflight status=%d body=%s", record.Code, record.Body.String())
	}

	member := newBackupTestEngine(service, "member")
	record = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/api/v8/backups/artifacts", strings.NewReader(`{"source":{"kind":"files","name":"files","path":"`+filepath.ToSlash(root)+`"},"confirm":true}`))
	request.Header.Set("Content-Type", "application/json")
	member.ServeHTTP(record, request)
	if record.Code != http.StatusForbidden {
		t.Fatalf("member mutation status=%d body=%s", record.Code, record.Body.String())
	}
}
