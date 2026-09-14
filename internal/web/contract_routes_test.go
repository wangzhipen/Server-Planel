package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/contract"
)

func TestContractRegistryPathsHaveMuxCoverage(t *testing.T) {
	server := NewServer(NewTestServices())
	for _, route := range contract.Routes() {
		if route.Name == "runtime.events" {
			// The SSE endpoint intentionally keeps the request open; its route is
			// covered by TestRuntimeEventsSendsReadyAndReconnectEvents.
			continue
		}
		path := strings.ReplaceAll(route.Path, "{hostId}", "contract-test-host")
		path = strings.ReplaceAll(path, "{taskId}", "contract-test-task")
		path = strings.ReplaceAll(path, "{backupId}", "contract-test-backup")
		path = strings.ReplaceAll(path, "{userId}", "contract-test-user")
		path = strings.ReplaceAll(path, "{workflowId}", "contract-test-workflow")
		path = strings.ReplaceAll(path, "{sessionId}", "contract-test-session")
		method := route.Method
		if method == "WS" {
			method = http.MethodGet
		}
		request := httptest.NewRequest(method, path, nil)
		record := httptest.NewRecorder()
		server.ServeHTTP(record, request)
		if record.Code == http.StatusNotFound {
			t.Errorf("contract route %s is not registered: %s %s", route.Name, method, path)
		}
	}
}
