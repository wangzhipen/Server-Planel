package web

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestV73RuntimeManifestAliasAndReadyStrongChecks(t *testing.T) {
	server := NewServer(NewTestServices())
	record := httptest.NewRecorder()
	server.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/runtime", nil))
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"apiContractHash"`) || !strings.Contains(record.Body.String(), `"featureManifest"`) {
		t.Fatalf("manifest response=%d body=%s", record.Code, record.Body.String())
	}
	ready := httptest.NewRecorder()
	server.ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/ready", nil))
	for _, marker := range []string{`"backend_version":true`, `"frontend_version":true`, `"feature_manifest":true`, `"agent_protocol":true`} {
		if !strings.Contains(ready.Body.String(), marker) {
			t.Fatalf("ready missing %s: %s", marker, ready.Body.String())
		}
	}
}

func TestV73RuntimeSSEEmitsCanonicalEventNames(t *testing.T) {
	server := NewServer(NewTestServices())
	httpServer := httptest.NewServer(server)
	defer httpServer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, httpServer.URL+"/api/runtime/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	for i := 0; i < 3; i++ {
		if _, err := reader.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}
	server.PublishRuntimeEvent("agent.changed")
	deadline := time.Now().Add(time.Second)
	var data strings.Builder
	for time.Now().Before(deadline) {
		line, readErr := reader.ReadString('\n')
		if readErr != nil {
			t.Fatal(readErr)
		}
		data.WriteString(line)
		if strings.Contains(data.String(), "event: agent_changed") {
			return
		}
	}
	t.Fatalf("canonical SSE event missing: %s", data.String())
}
