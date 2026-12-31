package aitools

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	_ "modernc.org/sqlite"
)

func TestPostActionVerifierAndWorkflowBinding(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	aiSvc := ai.NewService(db, ai.Config{})
	d := &Deps{AI: aiSvc}
	ctx := context.Background()

	// Create durable workflow via tool
	created, err := d.runWorkflowManage(ctx, ai.LocalCall{
		UserID:         "user-1",
		ConversationID: "conv-1", Role: "admin",
		Arguments: map[string]any{
			"action": "create",
			"goal":   "Verify local HTTP service",
			"steps": []any{
				map[string]any{"title": "HTTP check", "tool": "panel_verify_action", "risk": "read"},
			},
		},
	})
	if err != nil {
		t.Fatalf("create workflow failed: %v", err)
	}
	wf := created.(ai.AgentWorkflow)
	if wf.ConversationID != "conv-1" || wf.Contract.AutoRollback {
		t.Errorf("unscoped or misleading workflow: %+v", wf)
	}
	for _, action := range []string{"list", "create", "get", "advance", "rollback"} {
		args := map[string]any{"action": action, "workflowId": wf.ID, "stepIndex": 0, "status": "succeeded", "goal": "changed", "steps": []any{map[string]any{"title": "step"}}}
		if action == "list" || action == "create" {
			args["conversationId"] = "conv-1"
		}
		if _, err := d.runWorkflowManage(ctx, ai.LocalCall{UserID: "user-1", ConversationID: "conv-2", Role: "admin", Arguments: args}); err == nil {
			t.Errorf("%s accessed a different conversation", action)
		}
	}
	for _, index := range []any{nil, -1, 0.5, 101, "zero"} {
		if _, err := d.runWorkflowManage(ctx, ai.LocalCall{UserID: "user-1", ConversationID: "conv-1", Role: "admin", Arguments: map[string]any{"action": "advance", "workflowId": wf.ID, "stepIndex": index, "status": "running"}}); err == nil {
			t.Errorf("accepted invalid step index %v", index)
		}
	}

	verifyLoopbackForTests = true
	defer func() { verifyLoopbackForTests = false }()
	// Start a local test HTTP server returning 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	for _, bad := range []ai.LocalCall{{UserID: "user-1", Role: "admin"}, {UserID: "user-1", Role: "admin", ConversationID: "conv-2"}, {UserID: "user-1", Role: "readonly", ConversationID: "conv-1"}} {
		bad.Arguments = map[string]any{"category": "http", "target": srv.URL, "workflowId": wf.ID, "stepIndex": 0}
		if _, err := d.runVerifyAction(ctx, bad); err == nil {
			t.Errorf("workflow probe write without scope: %+v", bad)
		}
	}
	resAny, err := d.runVerifyAction(ctx, ai.LocalCall{
		UserID:         "user-1",
		ConversationID: "conv-1", Role: "admin",
		Arguments: map[string]any{
			"category":   "http",
			"target":     srv.URL,
			"workflowId": wf.ID,
			"stepIndex":  0,
		},
	})
	if err != nil {
		t.Fatalf("http verify failed: %v", err)
	}
	res := resAny.(VerificationResult)
	if !res.Passed || res.StatusCode != 200 {
		t.Fatalf("expected HTTP 200 passed, got %+v", res)
	}

	// Verify workflow step was automatically updated to succeeded + passed
	updated, err := aiSvc.GetWorkflow(ctx, "user-1", wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != ai.WorkflowSucceeded || updated.Steps[0].VerifyStatus != "passed" || updated.Steps[0].VerifySource != "probe" {
		t.Fatalf("expected workflow succeeded with verify passed, got status=%q verify=%q", updated.Status, updated.Steps[0].VerifyStatus)
	}
	if _, err := d.runVerifyAction(ctx, ai.LocalCall{UserID: "user-1", Role: "admin", ConversationID: "conv-1", Arguments: map[string]any{"category": "http", "target": srv.URL, "workflowId": wf.ID, "stepIndex": 0}}); err == nil {
		t.Error("claimed to record verification on a finished workflow")
	}

	// TCP verifier against listening server
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	tcpAny, err := d.runVerifyAction(ctx, ai.LocalCall{
		UserID:    "user-1",
		Arguments: map[string]any{"category": "tcp", "target": ln.Addr().String()},
	})
	if err != nil {
		t.Fatalf("tcp verify failed: %v", err)
	}
	if !tcpAny.(VerificationResult).Passed {
		t.Fatalf("expected tcp verify passed, got %+v", tcpAny)
	}
}

func TestVerifierRefusesLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	d := &Deps{}
	for _, call := range []map[string]any{{"category": "http", "target": srv.URL}, {"category": "tcp", "target": srv.Listener.Addr().String()}} {
		result, err := d.runVerifyAction(context.Background(), ai.LocalCall{UserID: "u", Arguments: call})
		if err != nil || result.(VerificationResult).Passed {
			t.Fatalf("%v reached the panel's loopback: %+v %v", call, result, err)
		}
	}
}
