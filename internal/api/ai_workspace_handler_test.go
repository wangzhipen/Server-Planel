package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type workspaceFilesStub struct{ err error }

func (s workspaceFilesStub) WorkspaceTree(_ context.Context, userID, role, id, dir string, depth int) (any, error) {
	if s.err != nil {
		return nil, s.err
	}
	return map[string]any{"user": userID, "id": id, "path": dir, "depth": depth}, nil
}

func (s workspaceFilesStub) WorkspaceRead(_ context.Context, userID, role, id, file string, start, lines int) (any, error) {
	return map[string]any{"path": file, "start": start, "lines": lines}, s.err
}

// Refusals reach the person; host failures stay generic.
func TestAIWorkspaceHandlerErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		err  error
		code int
		text string
	}{
		{nil, http.StatusOK, `"depth":2`},
		{core.ErrWorkspaceNotFound, http.StatusNotFound, "workspace not found"},
		{errors.New("ssh: private connection detail"), http.StatusInternalServerError, "host service unavailable"},
	} {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: "member"})
			c.Next()
		})
		RegisterAIWorkspaceRoutes(group, &AIWorkspaceHandler{Files: workspaceFilesStub{err: tc.err}})
		record := httptest.NewRecorder()
		engine.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/ai/workspaces/ws_1/tree?path=src", nil))
		if record.Code != tc.code || !strings.Contains(record.Body.String(), tc.text) || strings.Contains(record.Body.String(), "private") {
			t.Fatalf("%v: %d %s", tc.err, record.Code, record.Body.String())
		}
	}
}
