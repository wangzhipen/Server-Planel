package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestWorkflowHTTPApprovalAndIsolation(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	h := &AIWorkflowHandler{Core: ai.NewService(db, ai.Config{})}
	create := func(cid string) ai.AgentWorkflow {
		wf, err := h.Core.CreateWorkflow(context.Background(), "u", ai.WorkflowCreateInput{ConversationID: cid, Goal: "backup", Steps: []ai.WorkflowStepSpec{{Title: "backup", Risk: "L2"}}})
		if err != nil {
			t.Fatal(err)
		}
		return wf
	}
	create("c")
	wf := create("c")
	create("elsewhere")
	do := func(role string, method gin.HandlerFunc, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		record := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(record)
		c.Set("server.panel.principal", server.Principal{ID: "u", Role: role})
		c.Params = gin.Params{{Key: "workflowId", Value: wf.ID}}
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v8/ai/workflows?conversationId=c&limit=1", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		method(c)
		if record.Code != want {
			t.Errorf("%s want %d got %d %s", role, want, record.Code, record.Body.String())
		}
		return record
	}
	list := do("readonly", h.List, "", 200)
	var got struct {
		Workflows []ai.AgentWorkflow `json:"workflows"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &got); err != nil || len(got.Workflows) != 1 || got.Workflows[0].ID != wf.ID {
		t.Errorf("latest conversation: %v %v", len(got.Workflows), err)
	}
	for _, role := range []string{"readonly", "unknown"} {
		for _, method := range []gin.HandlerFunc{h.Create, h.Pause, h.Resume, h.Approve, h.Rollback} {
			do(role, method, "{}", 403)
		}
	}
	wf = create("fresh")
	for _, bad := range []string{`{"maxRisk":"L2",`, `{"timeoutSeconds":"oops"}`, `null`, `{} {}`} {
		do("admin", h.Approve, bad, 400)
	}
	do("member", h.Rollback, `{"reason":`, 400)
	do("member", h.Approve, `{"expectedUpdatedAt":"2000-01-01T00:00:00Z"}`, 409)
	do("member", h.Approve, "{}", 200)
	saved, err := h.Core.GetWorkflow(context.Background(), "u", wf.ID)
	if err != nil || saved.Contract.MaxRisk != "L1" || !saved.Contract.Approved || saved.Contract.AutoRollback {
		t.Errorf("unsafe defaults: %+v %v", saved.Contract, err)
	}
}
