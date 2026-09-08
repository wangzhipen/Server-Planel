package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
)

func TestReadyExposesAIAndBackupInitializationErrors(t *testing.T) {
	server := NewServer(Services{
		AI:           ai.NewService(nil, ai.Config{}),
		BackupCenter: backupcenter.NewService(nil, "", nil, nil),
	})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/ready", nil))

	body := response.Body.String()
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(body, `"ai":false`) || !strings.Contains(body, `"backup":false`) {
		t.Fatalf("ready response = %d %s", response.Code, body)
	}
}
