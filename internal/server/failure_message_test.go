package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestFailureRecorderKeepsPlainTextReasons(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct{ body, want string }{
		{"websocket: the client is not using the websocket protocol: 'upgrade' token not found in 'Connection' header\n", "websocket: the client is not using the websocket protocol: 'upgrade' token not found in 'Connection' header"},
		{`{"success":false,"message":"host access denied"}`, "host access denied"},
		{"<html><body>bad gateway</body></html>", ""},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		recorder := &failureRecorder{ResponseWriter: c.Writer}
		recorder.WriteHeader(http.StatusBadRequest)
		_, _ = recorder.Write([]byte(tc.body))
		if got := recorder.message(); got != tc.want {
			t.Fatalf("body %q: message = %q, want %q", tc.body, got, tc.want)
		}
	}
}
