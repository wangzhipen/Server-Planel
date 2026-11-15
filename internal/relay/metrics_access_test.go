package relay

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func TestRelayMetricsAreNotPublic(t *testing.T) {
	broker, err := NewBroker(Limits{}, remote.DefaultTargetPolicy(), nil)
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(ServerConfig{Broker: broker, PanelCredential: "panel-secret"})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		name, remote, forwarded, auth string
		want                          int
	}{
		{"internet", "203.0.113.9:4000", "", "", http.StatusUnauthorized},
		{"wrong credential", "203.0.113.9:4000", "", "Bearer nope", http.StatusUnauthorized},
		{"panel credential", "203.0.113.9:4000", "", "Bearer panel-secret", http.StatusOK},
		{"local scraper", "127.0.0.1:9100", "", "", http.StatusOK},
		{"relayed by a local proxy", "127.0.0.1:9100", "203.0.113.9", "", http.StatusUnauthorized},
	} {
		request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		request.RemoteAddr = item.remote
		if item.forwarded != "" {
			request.Header.Set("X-Forwarded-For", item.forwarded)
		}
		if item.auth != "" {
			request.Header.Set("Authorization", item.auth)
		}
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != item.want {
			t.Errorf("%s: got %d, want %d", item.name, recorder.Code, item.want)
		}
	}
}
