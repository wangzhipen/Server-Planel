package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMetricsAccessGuard(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	cases := []struct {
		name, remote, auth, token, forwarded string
		want                                 int
	}{
		{"loopback v4", "127.0.0.1:5555", "", "", "", http.StatusOK},
		{"loopback v6", "[::1]:5555", "", "", "", http.StatusOK},
		{"loopback relayed by nginx", "127.0.0.1:5555", "", "", "203.0.113.7", http.StatusUnauthorized},
		{"loopback relayed with token", "127.0.0.1:5555", "Bearer secret", "secret", "203.0.113.7", http.StatusOK},
		{"remote without token", "192.168.1.9:5555", "", "", "127.0.0.1", http.StatusUnauthorized},
		{"remote wrong token", "192.168.1.9:5555", "Bearer nope", "secret", "127.0.0.1", http.StatusUnauthorized},
		{"remote valid token", "192.168.1.9:5555", "Bearer secret", "secret", "127.0.0.1", http.StatusOK},
		{"empty token never matches", "192.168.1.9:5555", "Bearer ", "", "127.0.0.1", http.StatusUnauthorized},
	}
	for _, item := range cases {
		request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		request.RemoteAddr = item.remote
		if item.forwarded != "" {
			request.Header.Set("X-Forwarded-For", item.forwarded)
		}
		if item.auth != "" {
			request.Header.Set("Authorization", item.auth)
		}
		recorder := httptest.NewRecorder()
		metricsAccessGuard(ok, item.token).ServeHTTP(recorder, request)
		if recorder.Code != item.want {
			t.Errorf("%s: got %d, want %d", item.name, recorder.Code, item.want)
		}
	}
}
