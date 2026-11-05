package api

import (
	"context"
	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAIStreamCompletesThroughProductionAuditWrappers(t *testing.T) {
	engine := &core.Service{}
	run, err := engine.StartRun(context.Background(), "fixture", "fixture-stream", "", nil, func(_ context.Context, w io.Writer) error {
		_, err := io.WriteString(w, "data: fixture-tail\n\n")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var audits atomic.Int32
	gateway := server.NewGateway(server.Config{Authenticate: func(context.Context, *http.Request) (server.Principal, error) {
		return server.Principal{ID: "fixture", Role: "admin"}, nil
	}, Authorize: func(context.Context, server.Principal, *http.Request) error { return nil }, Audit: func(context.Context, server.Principal, *http.Request, int) { audits.Add(1) }})
	gateway.API().GET("/ai-stream-fixture", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		if err := run.Pump(c.Request.Context(), c.Writer, 0); err != nil {
			t.Error(err)
		}
	})
	httpServer := httptest.NewServer(gateway)
	defer httpServer.Close()
	response, err := http.Get(httpServer.URL + "/api/v8/ai-stream-fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || !strings.Contains(string(body), "fixture-tail") || !strings.Contains(string(body), "[DONE]") {
		t.Fatal("AI stream was truncated by production middleware")
	}
	if audits.Load() != 1 {
		t.Fatal("test did not exercise audit middleware")
	}
}
