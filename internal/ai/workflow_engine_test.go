package ai

import (
	"context"
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestDurableWorkflowLifecycle(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := NewService(db, Config{})
	ctx := context.Background()

	wf, err := svc.CreateWorkflow(ctx, "user-1", WorkflowCreateInput{
		ConversationID: "conv-1",
		Goal:           "Deploy site with HTTPS and firewall allow",
		Scenario:       "site_launch",
		AutoRollback:   true,
		Steps: []WorkflowStepSpec{
			{Title: "Inspect host", Tool: "list_hosts", Risk: "read"},
			{Title: "Configure proxy", Tool: "site_proxy", Risk: "L2"},
			{Title: "Verify HTTPS", Tool: "panel_verify_action", Risk: "read"},
		},
	})
	if err != nil {
		t.Fatalf("CreateWorkflow failed: %v", err)
	}
	if wf.Status != WorkflowWaitingApproval {
		t.Fatalf("expected waiting_approval for L2 workflow, got %q", wf.Status)
	}

	// Owner scoping check
	if _, err := svc.GetWorkflow(ctx, "user-2", wf.ID); err == nil {
		t.Fatal("expected another user to be denied access to workflow")
	}

	// Approve execution contract
	wf, err = svc.ApproveWorkflow(ctx, "user-1", wf.ID, WorkflowApproveInput{
		MaxRisk:      "L2",
		AllowedHosts: []string{"host-1"},
		AutoRollback: true,
	})
	if err != nil {
		t.Fatalf("ApproveWorkflow failed: %v", err)
	}
	if wf.Status != WorkflowRunning || !wf.Contract.Approved {
		t.Fatalf("expected running approved workflow, got status=%q approved=%v", wf.Status, wf.Contract.Approved)
	}

	// Contract authorization checks: L2 on host-1 allowed; L3 always denied; host-2 out of scope denied.
	if ok, _ := svc.WorkflowContractAllows(ctx, "user-1", "conv-1", "L2", "host-1", ""); !ok {
		t.Fatal("expected L2 on host-1 to be allowed by approved contract")
	}
	if ok, _ := svc.WorkflowContractAllows(ctx, "user-1", "conv-1", "L3", "host-1", ""); ok {
		t.Fatal("expected L3 to NEVER be auto-approved by contract")
	}
	if ok, _ := svc.WorkflowContractAllows(ctx, "user-1", "conv-1", "L2", "host-2", ""); ok {
		t.Fatal("expected out-of-scope host-2 to be denied by contract")
	}

	// Advance steps with idempotency & verification
	for i := 0; i < 3; i++ {
		wf, err = svc.UpdateWorkflowStep(ctx, "user-1", wf.ID, WorkflowStepUpdateInput{
			StepIndex:      i,
			Status:         StepSucceeded,
			IdempotencyKey: "idem-" + wf.Steps[i].ID,
			VerifyStatus:   "passed",
			VerifyNote:     "HTTP 200 OK",
		})
		if err != nil {
			t.Fatalf("step %d update failed: %v", i, err)
		}
	}
	if wf.Status != WorkflowSucceeded {
		t.Fatalf("expected succeeded after all steps complete, got %q", wf.Status)
	}

	// Pause / Resume / Rollback on a second workflow
	wf2, err := svc.CreateWorkflow(ctx, "user-1", WorkflowCreateInput{
		Goal:  "Check K8s",
		Steps: []WorkflowStepSpec{{Title: "Audit", Risk: "read"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	wf2, err = svc.PauseWorkflow(ctx, "user-1", wf2.ID)
	if err != nil || wf2.Status != WorkflowPaused {
		t.Fatalf("expected paused, got %q err=%v", wf2.Status, err)
	}
	wf2, err = svc.ResumeWorkflow(ctx, "user-1", wf2.ID)
	if err != nil || wf2.Status != WorkflowRunning {
		t.Fatalf("expected running after resume, got %q err=%v", wf2.Status, err)
	}
	wf2, err = svc.RollbackWorkflow(ctx, "user-1", wf2.ID, "verification failed")
	if err != nil || wf2.Status != WorkflowRolledBack {
		t.Fatalf("expected rolled_back, got %q err=%v", wf2.Status, err)
	}
}
