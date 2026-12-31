package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestWorkflowStopsCannotBeOverwritten(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, "u", WorkflowCreateInput{
		Goal: "Run checks", ConversationID: "c", AutoRollback: true,
		Steps: []WorkflowStepSpec{{}, {Title: "change", Tool: "db_backup_now", Risk: "l2"}, {Title: "check"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if wf.Steps[0].Index != 0 || wf.Steps[0].Risk != "L2" || wf.Status != WorkflowWaitingApproval || wf.Contract.AutoRollback {
		t.Errorf("unsafe plan: %+v", wf)
	}
	update := WorkflowStepUpdateInput{Status: StepSucceeded, VerifyStatus: "passed"}
	if _, err = s.UpdateWorkflowStep(ctx, "u", wf.ID, update); err == nil {
		t.Error("advanced without approval")
	}
	if _, err = s.PauseWorkflow(ctx, "u", wf.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.UpdateWorkflowStep(ctx, "u", wf.ID, update); err == nil {
		t.Error("advanced while paused")
	}
	wf, err = s.ResumeWorkflow(ctx, "u", wf.ID)
	if err != nil || wf.Status != WorkflowWaitingApproval {
		t.Errorf("resume bypassed approval: %s %v", wf.Status, err)
	}
	wf, err = s.ApproveWorkflow(ctx, "u", wf.ID, WorkflowApproveInput{MaxRisk: "L2", AllowedHosts: []string{"h"}, AutoRollback: true})
	if err != nil || wf.Contract.AutoRollback {
		t.Errorf("approval claims automatic restoration: %+v %v", wf.Contract, err)
	}
	for _, bad := range []WorkflowStepUpdateInput{{Status: "unknown"}, {Status: StepRolledBack}, {Status: StepSucceeded, StepIndex: 1}, {Status: StepRunning, VerifyStatus: "unverified"}} {
		if _, err = s.UpdateWorkflowStep(ctx, "u", wf.ID, bad); err == nil {
			t.Errorf("bad progress accepted: %+v", bad)
		}
	}
	update.VerifyStatus = "failed"
	wf, err = s.UpdateWorkflowStep(ctx, "u", wf.ID, update)
	if err != nil || wf.Status != WorkflowFailed || wf.Steps[0].Status != StepFailed {
		t.Errorf("failed verification ignored: %+v %v", wf, err)
	}
	wf, err = s.RollbackWorkflow(ctx, "u", wf.ID, "operator")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	raw, _ := json.Marshal(wf)
	_ = json.Unmarshal(raw, &body)
	if body["rollbackScope"] != "workflow_only" || body["resourcesRestored"] != false || wf.Steps[0].Status != StepFailed {
		t.Errorf("workflow closure misstates resource state or lost failure: %+v", body)
	}
	if _, err = s.UpdateWorkflowStep(ctx, "u", wf.ID, update); err == nil {
		t.Error("reopened closed workflow")
	}
	if _, err = s.ApproveWorkflow(ctx, "u", wf.ID, WorkflowApproveInput{}); err == nil {
		t.Error("reapproved closed workflow")
	}
}

func TestWorkflowContractChecksActualToolAndTargetOnce(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	var plan WorkflowCreateInput
	if err := json.Unmarshal([]byte(`{"conversationId":"c","goal":"backup","steps":[{"title":"backup","tool":"db_backup_now","risk":"L2","arguments":{"engine":"mysql","database":"shop"}}]}`), &plan); err != nil {
		t.Fatal(err)
	}
	wf, err := s.CreateWorkflow(ctx, "u", plan)
	if err != nil {
		t.Fatal(err)
	}
	wf, err = s.ApproveWorkflow(ctx, "u", wf.ID, workflowGrant(t, wf))
	if err != nil {
		t.Fatal(err)
	}
	if allowed, _ := s.WorkflowContractAllows(ctx, "u", "c", "L2", "", ""); allowed {
		t.Error("no target matched a host-scoped grant")
	}
	var runs atomic.Int32
	tool := LocalTool{Name: "db_backup_now", Risk: "L2", Parameters: map[string]any{"properties": map[string]any{"hostId": map[string]any{}}},
		Run:    func(context.Context, LocalCall) (any, error) { runs.Add(1); return map[string]any{"ok": true}, nil },
		Verify: func(context.Context, LocalCall, any) Verification { return Verification{OK: true, Detail: "verified"} },
	}
	in := ChatRequest{UserID: "u", UserRole: "admin", ConversationID: "c", HostID: "h"}
	invoke := func(req ChatRequest, local LocalTool, args map[string]any) MCPConfirmation {
		t.Helper()
		_, e, card := s.invokeTool(ctx, "u", req, local.Name, args, []MCPTool{{Name: local.Name, local: &local, Parameters: local.Parameters, Risk: local.Risk}})
		if e != nil {
			t.Fatal(e)
		}
		return card
	}
	other := in
	other.HostID = "other"
	another := tool
	another.Name = "host_service_action"
	high := tool
	high.RiskFor = func(map[string]any) string { return "L3" }
	exact := map[string]any{"engine": "mysql", "database": "shop"}
	for _, tc := range []struct {
		request ChatRequest
		tool    LocalTool
		args    map[string]any
	}{
		{other, tool, nil}, {in, another, map[string]any{"hostId": "h"}},
		{in, tool, map[string]any{"hostId": "h", "hostIds": []any{"other"}}},
		{in, tool, map[string]any{"hostId": "h", "workspaceId": "other"}},
		{in, tool, map[string]any{"hostId": "h", "clusterId": "other"}},
		{in, tool, map[string]any{"hostId": "h", "body": map[string]any{"hostId": "other"}}},
		{in, tool, nil}, {in, high, exact},
		{in, tool, map[string]any{"database": "other", "engine": "mysql"}},
		{in, tool, map[string]any{"database": "shop", "engine": "postgresql"}},
		{in, tool, map[string]any{"database": "shop", "engine": "mysql", "other": true}},
		{in, tool, map[string]any{"database": "shop"}},
	} {
		if c := invoke(tc.request, tc.tool, tc.args); c.Token == "" {
			t.Errorf("out-of-scope %s %v granted", tc.tool.Name, tc.args)
		}
	}
	if runs.Load() != 0 {
		t.Errorf("out-of-scope executions: %d", runs.Load())
	}
	if c := invoke(in, tool, exact); c.Token != "" {
		t.Fatal("expected approved current step")
	}
	if c := invoke(in, tool, exact); c.Token == "" || runs.Load() != 1 {
		t.Errorf("approval reused: %d", runs.Load())
	}
	stored, err := s.GetWorkflow(ctx, "u", wf.ID)
	if err != nil || stored.Status != WorkflowSucceeded || stored.Steps[0].Evidence == "" || stored.Steps[0].VerifyStatus != "passed" {
		t.Errorf("missing verified record: %+v %v", stored, err)
	}
}

func workflowGrant(t *testing.T, wf AgentWorkflow) WorkflowApproveInput {
	t.Helper()
	var approval WorkflowApproveInput
	b, err := json.Marshal(map[string]any{"expectedUpdatedAt": wf.UpdatedAt, "allowedHosts": []string{"h"}, "maxRisk": "L2", "autoStepIds": []string{wf.Steps[0].ID}})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &approval); err != nil {
		t.Fatal(err)
	}
	return approval
}

func TestWorkflowGrantOrderAndReceipts(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	// RFC3339Nano drops trailing zeroes. The older string ending in ".1Z"
	// sorts after ".1001Z" if persisted at variable precision.
	at := time.Date(2026, 11, 1, 0, 0, 0, 100000000, time.UTC)
	insert := func(id string, created time.Time) AgentWorkflow {
		wf := AgentWorkflow{ID: id, UserID: "u", ConversationID: "c", Status: WorkflowWaitingApproval,
			Steps: []WorkflowStep{{ID: "reload", Tool: "host_service_action", Risk: "L2", Status: StepPending,
				Arguments: map[string]string{"service": "nginx", "action": "reload"}}},
			CreatedAt: created, UpdatedAt: created}
		if err := s.insertWorkflow(ctx, wf); err != nil {
			t.Fatal(err)
		}
		return wf
	}
	old := insert("z", at)
	latest := insert("a", at.Add(100*time.Microsecond))
	if rows, err := s.ListWorkflows(ctx, "u", "c", 1); err != nil || len(rows) != 1 || rows[0].ID != latest.ID {
		t.Errorf("newest workflow lost: %v, %v", rows, err)
	}
	if _, err := s.ApproveWorkflow(ctx, "u", old.ID, workflowGrant(t, old)); !errors.Is(err, ErrWorkflowConflict) {
		t.Errorf("granted a superseded workflow: %v", err)
	}
	if _, err := s.ApproveWorkflow(ctx, "u", latest.ID, workflowGrant(t, latest)); err != nil {
		t.Fatal(err)
	}
	for _, update := range []WorkflowStepUpdateInput{
		{Status: StepSucceeded}, {Status: StepSkipped},
		{Status: StepSucceeded, VerifyStatus: "passed", VerifySource: "probe"},
		{Status: StepRunning, VerifyStatus: "passed"},
	} {
		if _, err := s.UpdateWorkflowStep(ctx, "u", latest.ID, update); !errors.Is(err, ErrWorkflowInvalid) {
			t.Errorf("accepted report without tool receipt: %+v, %v", update, err)
		}
	}
}

func TestWorkflowGrantIsExplicitAndSingleUse(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	in := ChatRequest{UserID: "u", UserRole: "member", ConversationID: "c", HostID: "h"}
	tool := LocalTool{Name: "host_service_action", Risk: "L2", Parameters: map[string]any{"properties": map[string]any{"hostId": map[string]any{}}}, Verify: func(context.Context, LocalCall, any) Verification { return Verification{OK: true} }}
	args := map[string]any{"service": "nginx", "action": "reload", "hostId": "h"}
	makePlan := func() AgentWorkflow {
		var plan WorkflowCreateInput
		if err := json.Unmarshal([]byte(`{"conversationId":"c","goal":"service","steps":[{"title":"reload","tool":"host_service_action","risk":"L2","arguments":{"service":"nginx","action":"reload"}}]}`), &plan); err != nil {
			t.Fatal(err)
		}
		wf, err := s.CreateWorkflow(ctx, "u", plan)
		if err != nil {
			t.Fatal(err)
		}
		return wf
	}
	plan := makePlan()
	old := workflowGrant(t, plan)
	if _, err := s.ApproveWorkflow(ctx, "u", plan.ID, WorkflowApproveInput{AllowedHosts: []string{"h"}, MaxRisk: "L2"}); err != nil {
		t.Fatal(err)
	}
	if s.claimWorkflowStep(ctx, in, tool, "h", "L2", args) != nil {
		t.Error("plan-only approval allowed a host change")
	}
	if _, err := s.ApproveWorkflow(ctx, "u", plan.ID, old); !errors.Is(err, ErrWorkflowConflict) {
		t.Errorf("stale approval: %v", err)
	}
	approve := func(wf AgentWorkflow) AgentWorkflow {
		wf, err := s.ApproveWorkflow(ctx, "u", wf.ID, workflowGrant(t, wf))
		if err != nil {
			t.Fatal(err)
		}
		return wf
	}
	wf := approve(makePlan())
	for _, invalid := range []map[string]any{{"service": "docker", "action": "reload"}, {"service": "nginx", "action": "stop"}, {"service": "nginx", "action": []string{"reload"}}} {
		if s.claimWorkflowStep(ctx, in, tool, "h", "L2", invalid) != nil {
			t.Errorf("granted %v", invalid)
		}
	}
	wf = approve(makePlan())
	wf.Contract.ApprovedAt = time.Now().Add(-2 * time.Hour)
	if _, err := s.updateWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	if s.claimWorkflowStep(ctx, in, tool, "h", "L2", args) != nil {
		t.Error("expired approval")
	}
	wf = approve(makePlan())
	var group sync.WaitGroup
	claimed := make(chan *AgentWorkflow, 12)
	for i := 0; i < cap(claimed); i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if claim := s.claimWorkflowStep(ctx, in, tool, "h", "L2", args); claim != nil {
				claimed <- claim
			}
		}()
	}
	group.Wait()
	if len(claimed) != 1 {
		t.Fatalf("claims=%d", len(claimed))
	}
	if _, err := s.PauseWorkflow(ctx, "u", wf.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.finishWorkflowStep(ctx, <-claimed, map[string]any{"verified": false, "changeId": "op-id"}, nil); err != nil {
		t.Fatal(err)
	}
	paused, err := s.GetWorkflow(ctx, "u", wf.ID)
	if err != nil || paused.Status != WorkflowPaused || paused.Steps[0].Status != StepFailed || paused.Steps[0].Evidence != "op-id" {
		t.Fatalf("stale receipt overwrote pause: %+v, %v", paused, err)
	}
	failed, err := s.ResumeWorkflow(ctx, "u", wf.ID)
	if err != nil || failed.Status != WorkflowFailed {
		t.Errorf("lost failed verification: %+v %v", failed, err)
	}
	older := approve(makePlan())
	newer := makePlan()
	if _, err := s.PauseWorkflow(ctx, "u", older.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResumeWorkflow(ctx, "u", older.ID); err != nil {
		t.Fatal(err)
	}
	if s.claimWorkflowStep(ctx, in, tool, "h", "L2", args) != nil {
		t.Errorf("editing old workflow brought it in front of %s", newer.ID)
	}
}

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
