package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

func TestV73AIRuntimeEndpointsAreReadOnlyAndWhitelisted(t *testing.T) {
	services := NewTestServices()
	services.Monitor = &fakeMonitoringCollector{sample: monitoring.Sample{CapturedAt: time.Unix(10, 0), CPU: monitoring.CPUSample{Usage: 12}, Memory: monitoring.MemorySample{Usage: 30}, Disk: []monitoring.DiskSample{{Usage: 20}}, ServiceStatus: "healthy"}}
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"health", "incidents", "context"} {
		record := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/api/v7/ai/"+endpoint+"?hostId=host-1", nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		server.ServeHTTP(record, request)
		if record.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", endpoint, record.Code, record.Body.String())
		}
		if strings.Contains(strings.ToLower(record.Body.String()), "password") || strings.Contains(strings.ToLower(record.Body.String()), "token") {
			t.Fatalf("%s leaked sensitive marker: %s", endpoint, record.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(record.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
	}
}
