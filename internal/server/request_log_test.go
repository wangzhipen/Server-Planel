package server

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"github.com/gin-gonic/gin"
)

func requestLogGateway(seen *logctx.Fields) *Gateway {
	gateway := NewGateway(Config{Audit: func(context.Context, Principal, *http.Request, int) {}, Authenticate: func(context.Context, *http.Request) (Principal, error) {
		return Principal{ID: "u1", Username: "alice", Role: "admin"}, nil
	}, Authorize: func(context.Context, Principal, *http.Request) error { return nil }})
	gateway.API().GET("/hosts/:hostId/docker/containers", func(c *gin.Context) {
		*seen = logctx.From(c.Request.Context())
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "docker daemon\nis down"})
	})
	return gateway
}

func TestFailedRequestLogLineCarriesTheRequestChain(t *testing.T) {
	var out bytes.Buffer
	previous, flags := log.Writer(), log.Flags()
	log.SetOutput(&out)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(previous); log.SetFlags(flags) })

	var seen logctx.Fields
	gateway := requestLogGateway(&seen)
	request := httptest.NewRequest(http.MethodGet, "/api/v8/hosts/web-1/docker/containers", nil)
	request.Header.Set("X-Request-ID", "client-req-0001")
	response := httptest.NewRecorder()
	gateway.ServeHTTP(response, request)

	if response.Header().Get("X-Request-ID") != "client-req-0001" {
		t.Fatalf("request ID: %q", response.Header().Get("X-Request-ID"))
	}
	if seen.RequestID != "client-req-0001" || seen.User != "alice" || seen.Module != "docker" {
		t.Fatalf("handler context: %+v", seen)
	}
	line := out.String()
	for _, want := range []string{"ERROR request failed", "request_id=client-req-0001", "user=alice", "host=web-1", "module=docker", "status=500", `error="docker daemon\nis down"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("log line lacks %q: %s", want, line)
		}
	}
	if strings.Count(strings.TrimSpace(line), "\n") != 0 {
		t.Fatalf("one failure must be one line: %q", line)
	}
}

func TestForgedRequestIDIsReplaced(t *testing.T) {
	var seen logctx.Fields
	gateway := requestLogGateway(&seen)
	request := httptest.NewRequest(http.MethodGet, "/api/v8/hosts/web-1/docker/containers", nil)
	request.Header.Set("X-Request-ID", "x request_id=forged")
	response := httptest.NewRecorder()
	gateway.ServeHTTP(response, request)
	got := response.Header().Get("X-Request-ID")
	if got == "x request_id=forged" || len(got) != 36 || seen.RequestID != got {
		t.Fatalf("forged ID kept: header %q context %q", got, seen.RequestID)
	}
}
