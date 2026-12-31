package ai

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Persist only the two public arguments displayed in the approval bar.
// Arbitrary tool input may contain secrets or select a different resource.
var workflowTarget = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:-]{0,127}$`)

func validWorkflowArguments(tool string, args map[string]string) bool {
	if len(args) != 2 {
		return false
	}
	switch tool {
	case "host_service_action":
		switch args["action"] {
		case "start", "stop", "restart", "reload", "enable", "disable":
			return workflowTarget.MatchString(args["service"])
		}
	case "db_backup_now":
		return (args["engine"] == "mysql" || args["engine"] == "postgresql") && workflowTarget.MatchString(args["database"])
	}
	return false
}

func validWorkflowGrant(wf AgentWorkflow, in WorkflowApproveInput) bool {
	if wf.ConversationID == "" || len(in.AllowedHosts) != 1 || len(in.AllowedClusters) != 0 || in.SandboxFirst ||
		len(in.AutoStepIDs) > len(wf.Steps) || wf.Status != WorkflowWaitingApproval {
		return false
	}
	if id := in.AllowedHosts[0]; id == "" || strings.TrimSpace(id) != id {
		return false
	}
	requested := make(map[string]bool, len(in.AutoStepIDs))
	for _, id := range in.AutoStepIDs {
		if id == "" || requested[id] {
			return false
		}
		requested[id] = true
	}
	for _, step := range wf.Steps {
		if !requested[step.ID] {
			continue
		}
		if step.Risk != "L2" || step.ClaimedAt != nil || (step.Status != StepPending && step.Status != StepWaitingApproval) || !validWorkflowArguments(step.Tool, step.Arguments) {
			return false
		}
		delete(requested, step.ID)
	}
	return len(requested) == 0
}

func matchesWorkflowArguments(step WorkflowStep, args map[string]any, hostID string) bool {
	if !validWorkflowArguments(step.Tool, step.Arguments) {
		return false
	}
	for key, value := range step.Arguments {
		if got, ok := args[key].(string); !ok || got != value {
			return false
		}
	}
	if id, ok := args["hostId"]; ok {
		return id == hostID && len(args) == len(step.Arguments)+1
	}
	return len(args) == len(step.Arguments)
}

// WorkflowContractAllows reports the broad scope for display and planning.
// Execution additionally needs a matching tool and an atomic step claim.
func (s *Service) WorkflowContractAllows(ctx context.Context, userID, conversationID, risk, hostID, clusterID string) (bool, string) {
	risk = strings.ToUpper(strings.TrimSpace(risk))
	if risk == "READ" {
		return true, ""
	}
	wf, ok := s.workflowInScope(ctx, userID, conversationID, risk, hostID, clusterID)
	return ok, wf.ID
}

func (s *Service) workflowInScope(ctx context.Context, userID, conversationID, risk, hostID, clusterID string) (AgentWorkflow, bool) {
	if s == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(conversationID) == "" || (risk != "L1" && risk != "L2") {
		return AgentWorkflow{}, false
	}
	hostID, clusterID = strings.TrimSpace(hostID), strings.TrimSpace(clusterID)
	if hostID == "" && clusterID == "" {
		return AgentWorkflow{}, false
	}
	// Never search historical grants for one that fits a new request.
	list, err := s.ListWorkflows(ctx, userID, conversationID, 1)
	if err != nil || len(list) != 1 {
		return AgentWorkflow{}, false
	}
	wf := list[0]
	c := wf.Contract
	now := time.Now().UTC()
	if wf.Status != WorkflowRunning || len(wf.Steps) == 0 || !c.Approved || c.ApprovedBy != userID ||
		c.ApprovedAt.IsZero() || c.ApprovedAt.After(now) || c.TimeoutSeconds <= 0 || c.TimeoutSeconds > 3600 ||
		!now.Before(c.ApprovedAt.Add(time.Duration(c.TimeoutSeconds)*time.Second)) ||
		(c.SandboxFirst && c.SandboxStatus != "passed") || (c.MaxRisk != "L2" && (c.MaxRisk != "L1" || risk != "L1")) {
		return AgentWorkflow{}, false
	}
	// Empty allowlists authorize no targets. Both IDs and grants are exact.
	if (hostID != "" || len(c.AllowedHosts) > 0) && (hostID == "" || !slices.Contains(c.AllowedHosts, hostID)) ||
		(clusterID != "" || len(c.AllowedClusters) > 0) && (clusterID == "" || !slices.Contains(c.AllowedClusters, clusterID)) {
		return AgentWorkflow{}, false
	}
	return wf, true
}

// Only operations with one explicit, auditable host and a real verification
// are eligible. Shell, project, multi-target, generic API and MCP calls use
// their normal per-action controls. Never infer a host from arbitrary input.
func (s *Service) claimWorkflowStep(ctx context.Context, input ChatRequest, tool LocalTool, hostID, risk string, args map[string]any) *AgentWorkflow {
	if input.Headless || input.SubAgent != nil || (input.UserRole != "admin" && input.UserRole != "member" && input.UserRole != "user") ||
		tool.Verify == nil || !hostBound(tool.Parameters) || takesWorkspace(tool) || hostID == "" {
		return nil
	}
	switch tool.Name {
	case "db_backup_now":
		if input.UserRole != "admin" {
			return nil
		}
	case "host_service_action":
	default:
		return nil
	}
	if risk != "L2" || input.HostID != hostID {
		return nil
	}
	wf, ok := s.workflowInScope(ctx, input.UserID, input.ConversationID, risk, hostID, "")
	if !ok {
		return nil
	}
	step := &wf.Steps[wf.CurrentStep]
	if step.Tool != tool.Name || step.Risk != risk || step.ClaimedAt != nil || (step.Status != StepRunning && step.Status != StepPending) ||
		len(wf.Contract.AllowedHosts) != 1 || !slices.Contains(wf.Contract.AutoStepIDs, step.ID) || !matchesWorkflowArguments(*step, args, hostID) {
		return nil
	}
	now := time.Now().UTC()
	step.Status, step.ClaimedAt = StepRunning, &now
	if step.StartedAt == nil {
		step.StartedAt = &now
	}
	claimed, err := s.saveWorkflow(ctx, wf, true)
	if err != nil {
		return nil
	}
	return &claimed
}

// Persist the real receipt even if the operator paused during execution.
// Never replay a host operation to repair a failed progress write.
func (s *Service) finishWorkflowStep(ctx context.Context, claim *AgentWorkflow, change map[string]any, runErr error) error {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	wf := *claim
	for attempt := 0; attempt < 3; attempt++ {
		step := &wf.Steps[claim.CurrentStep]
		if step.ID != claim.Steps[claim.CurrentStep].ID || step.ClaimedAt == nil || step.Status != StepRunning {
			return ErrWorkflowConflict
		}
		now := time.Now().UTC()
		step.FinishedAt = &now
		step.Status = StepFailed
		if runErr != nil {
			step.Error = "执行失败，请查看工具回执"
		} else {
			step.VerifySource = "tool"
			step.VerifyStatus = "failed"
			step.Evidence, _ = change["changeId"].(string)
			if ok, _ := change["verified"].(bool); ok {
				step.Status, step.VerifyStatus = StepSucceeded, "passed"
			}
		}
		wf.CurrentStep = nextWorkflowStep(wf.Steps)
		if wf.Status == WorkflowRunning {
			wf.Status = recomputeWorkflowStatus(wf.Steps)
		}
		_, err := s.updateWorkflow(writeCtx, wf)
		if !errors.Is(err, ErrWorkflowConflict) {
			return err
		}
		wf, err = s.GetWorkflow(writeCtx, claim.UserID, claim.ID)
		if err != nil {
			return err
		}
		if claim.CurrentStep >= len(wf.Steps) {
			return ErrWorkflowConflict
		}
	}
	return ErrWorkflowConflict
}
