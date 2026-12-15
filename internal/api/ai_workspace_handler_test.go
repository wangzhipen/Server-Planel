package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aitools"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type workspaceFilesStub struct{ err error }

func (s workspaceFilesStub) WorkspaceOpenLocal(context.Context, string, string, string, string) (any, error) {
	return nil, nil
}

func (s workspaceFilesStub) WorkspaceTree(_ context.Context, userID, role, id, dir string, depth int) (any, error) {
	if s.err != nil {
		return nil, s.err
	}
	return map[string]any{"user": userID, "id": id, "path": dir, "depth": depth}, nil
}

func (s workspaceFilesStub) WorkspaceFiles(_ context.Context, userID, role, id string) (any, error) {
	if s.err != nil {
		return nil, s.err
	}
	return map[string]any{"files": []string{"a.go"}, "truncated": false}, nil
}

func (s workspaceFilesStub) WorkspaceRead(_ context.Context, userID, role, id, file string, start, lines int) (any, error) {
	return map[string]any{"path": file, "start": start, "lines": lines}, s.err
}

func (s workspaceFilesStub) WorkspaceRevert(_ context.Context, userID, role, id string, changeIDs, paths []string, runID string, force bool) (any, error) {
	return map[string]any{"changeIds": changeIDs, "paths": paths, "runId": runID, "force": force}, s.err
}

func (s workspaceFilesStub) WorkspaceFile(_ context.Context, userID, role, id, file, changeID string) (any, error) {
	return map[string]any{"path": file, "changeId": changeID}, s.err
}

func (s workspaceFilesStub) WorkspaceSave(_ context.Context, userID, role, id, file, content, expectedHash string) (any, error) {
	return map[string]any{"path": file}, s.err
}

func (s workspaceFilesStub) WorkspaceBuild(_ context.Context, userID, role, id string) (any, error) {
	return map[string]any{}, s.err
}

func (s workspaceFilesStub) StopPreview(_ context.Context, userID, role, id, token string) error {
	return s.err
}

func (s workspaceFilesStub) WorkspaceTerminals(context.Context, string, string, string) (any, error) {
	return []any{}, s.err
}

func (s workspaceFilesStub) WorkspaceTerminalRead(_ context.Context, userID, role, id, termID string, offset int64) (any, error) {
	return map[string]any{"termId": termID, "offset": offset}, s.err
}

func (s workspaceFilesStub) WorkspaceTerminalInput(context.Context, string, string, string, string, string, string, bool, bool) error {
	return s.err
}

func (s workspaceFilesStub) WorkspaceStaged(context.Context, string, string, string) (any, error) {
	return map[string]any{}, nil
}

func (s workspaceFilesStub) WorkspaceStagedDecide(context.Context, string, string, string, string, bool, []int, string) (any, error) {
	return map[string]any{}, nil
}

func (s workspaceFilesStub) WorkspaceLSP(_ context.Context, _, _, _ string, input aitools.EditorLSPInput) (any, error) {
	return map[string]any{"op": input.Op, "path": input.Path, "line": input.Line, "column": input.Column}, nil
}

func (s workspaceFilesStub) WorkspaceTerminalClose(context.Context, string, string, string, string) error {
	return s.err
}

// The revert request reaches the workspace tools as sent.
func TestAIWorkspaceRevertPassesTheRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: "member"})
		c.Next()
	})
	RegisterAIWorkspaceRoutes(group, &AIWorkspaceHandler{Files: workspaceFilesStub{}})
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodPost, "/api/v8/ai/workspaces/ws_1/revert", strings.NewReader(`{"changeIds":["wsc_1"],"force":true}`)))
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"changeIds":["wsc_1"]`) || !strings.Contains(record.Body.String(), `"force":true`) {
		t.Fatalf("%d %s", record.Code, record.Body.String())
	}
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

// A save over a file that changed since it was opened answers 409 with the
// current hash, so the editor can offer reload or overwrite.
func TestAIWorkspaceSaveConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: "member"})
		c.Next()
	})
	RegisterAIWorkspaceRoutes(group, &AIWorkspaceHandler{Files: workspaceFilesStub{err: aitools.SaveConflict{Current: "abc"}}})
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodPut, "/api/v8/ai/workspaces/ws_1/file", strings.NewReader(`{"path":"a.go","content":"x","expectedHash":"old"}`)))
	if record.Code != http.StatusConflict || !strings.Contains(record.Body.String(), `"currentHash":"abc"`) {
		t.Fatalf("%d %s", record.Code, record.Body.String())
	}
}
