package aiops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/aireadiness"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

type Registry interface {
	Tool(string) (mcp.ToolDefinition, mcp.Connector, error)
}

type Gateway interface {
	Plan(context.Context, mcp.User, string, string, map[string]any) (mcp.ConfirmationPlan, error)
	Confirm(context.Context, mcp.User, string) (any, error)
	Invoke(context.Context, mcp.User, string, string, map[string]any) (any, error)
}

type Readiness interface {
	ToolAvailable(context.Context, string, string, string, mcp.ToolDefinition) bool
}

type TaskReader interface {
	Get(context.Context, string, string, string) (taskcenter.Task, error)
}

type Config struct {
	Store     Store
	Registry  Registry
	Gateway   Gateway
	Readiness Readiness
	Tasks     TaskReader
	Audit     audit.Recorder
	Now       func() time.Time
}

type Service struct {
	store     Store
	registry  Registry
	gateway   Gateway
	readiness Readiness
	tasks     TaskReader
	audit     audit.Recorder
	now       func() time.Time
	mu        sync.Mutex
	locks     map[string]*sync.Mutex
}

func NewService(config Config) *Service {
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &Service{store: config.Store, registry: config.Registry, gateway: config.Gateway, readiness: config.Readiness, tasks: config.Tasks, audit: config.Audit, now: now, locks: map[string]*sync.Mutex{}}
}

type PlanInput struct {
	Goal  Goal   `json:"goal"`
	Steps []Step `json:"steps"`
}

func (s *Service) Plan(ctx context.Context, actor hosts.User, input PlanInput) (Plan, error) {
	if s == nil || s.store == nil || s.registry == nil || s.gateway == nil {
		return Plan{}, ErrInvalidPlan
	}
	if strings.TrimSpace(actor.ID) == "" || strings.TrimSpace(actor.Role) == "" {
		return Plan{}, ErrDenied
	}
	if len(input.Steps) == 0 || len(input.Steps) > 32 {
		return Plan{}, ErrInvalidPlan
	}
	now := s.now().UTC()
	goal := input.Goal
	goal.GoalID = uuid.NewString()
	goal.UserID = actor.ID
	goal.Intent = strings.TrimSpace(goal.Intent)
	goal.TargetType = strings.TrimSpace(goal.TargetType)
	if goal.Intent == "" || goal.TargetType == "" {
		return Plan{}, ErrInvalidPlan
	}
	goal.HostIDs = uniqueStrings(goal.HostIDs)
	steps := make([]Step, len(input.Steps))
	hasWrite := false
	for i, proposed := range input.Steps {
		step := proposed
		step.Arguments = cloneOptionalMap(proposed.Arguments)
		step.VerificationArguments = cloneOptionalMap(proposed.VerificationArguments)
		step.StepID = uuid.NewString()
		step.Tool = strings.ToLower(strings.TrimSpace(step.Tool))
		step.Action = strings.TrimSpace(step.Action)
		if step.Tool == "" {
			return Plan{}, ErrInvalidPlan
		}
		tool, _, err := s.registry.Tool(step.Tool)
		if err != nil {
			return Plan{}, err
		}
		step.Module = aireadiness.ModuleForTool(tool.Name)
		step.ReadOnly = tool.ReadOnly
		step.Destructive = !tool.ReadOnly && strings.EqualFold(strings.TrimSpace(tool.Risk), "L3")
		if step.Action == "" {
			step.Action = tool.Name
		}
		if tool.HostRequired || requiresHost(tool.Permission) {
			step.TargetHostID = strings.TrimSpace(step.TargetHostID)
			if step.TargetHostID == "" && len(goal.HostIDs) == 1 {
				step.TargetHostID = goal.HostIDs[0]
			}
			if step.TargetHostID == "" {
				return Plan{}, ErrTargetRequired
			}
			if len(goal.HostIDs) > 0 && !containsString(goal.HostIDs, step.TargetHostID) {
				return Plan{}, ErrDenied
			}
		}
		if s.readiness != nil && !s.readiness.ToolAvailable(ctx, actor.ID, actor.Role, step.TargetHostID, tool) {
			return Plan{}, ErrReadiness
		}
		if step.Verification != "" {
			step.Verification = strings.ToLower(strings.TrimSpace(step.Verification))
			verificationTool, _, verificationErr := s.registry.Tool(step.Verification)
			if verificationErr != nil || !verificationTool.ReadOnly {
				return Plan{}, ErrInvalidPlan
			}
			if step.VerificationArguments == nil {
				// Keep plans concise when a write and its verifier share fields,
				// while excluding write-only arguments the verifier does not accept.
				step.VerificationArguments = map[string]any{}
				for name, value := range step.Arguments {
					if _, accepted := verificationTool.InputSchema.Properties[name]; accepted {
						step.VerificationArguments[name] = value
					}
				}
			}
			if (verificationTool.HostRequired || requiresHost(verificationTool.Permission)) && step.TargetHostID == "" {
				return Plan{}, ErrTargetRequired
			}
			if err := mcp.ValidateArguments(verificationTool.InputSchema, step.VerificationArguments); err != nil {
				return Plan{}, ErrInvalidPlan
			}
			if s.readiness != nil && !s.readiness.ToolAvailable(ctx, actor.ID, actor.Role, step.TargetHostID, verificationTool) {
				return Plan{}, ErrReadiness
			}
		}
		if !tool.ReadOnly {
			hasWrite = true
			if !strings.EqualFold(actor.Role, "admin") {
				return Plan{}, mcp.ErrDenied
			}
			confirmation, err := s.gateway.Plan(ctx, mcp.User{ID: actor.ID, Username: actor.ID, Role: actor.Role}, step.TargetHostID, tool.Name, cloneMap(step.Arguments))
			if err != nil {
				return Plan{}, err
			}
			step.ConfirmationToken = confirmation.Token
		}
		step.Status = "PENDING"
		step.Evidence = Unknown
		steps[i] = step
	}
	goal.CreatedAt = now
	plan := Plan{PlanID: uuid.NewString(), Goal: goal, Version: 1, State: Ready, Steps: steps, CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(10 * time.Minute)}
	if hasWrite {
		plan.State = WaitingConfirmation
		plan.ConfirmationToken = uuid.NewString()
	}
	plan.Digest = digest(plan)
	if _, err := s.store.Create(ctx, plan); err != nil {
		return Plan{}, err
	}
	s.record(ctx, actor, "ai.ops.plan", plan.PlanID, "success", "AI Ops plan created")
	return publicPlan(plan), nil
}

func (s *Service) Get(ctx context.Context, actor hosts.User, id string) (Plan, error) {
	if s == nil || s.store == nil {
		return Plan{}, ErrNotFound
	}
	plan, err := s.store.Get(ctx, actor.ID, strings.TrimSpace(id))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Plan{}, ErrNotFound
		}
		return Plan{}, err
	}
	if plan.Goal.UserID != actor.ID {
		return Plan{}, ErrDenied
	}
	if plan.Digest == "" || plan.Digest != digest(plan) {
		return Plan{}, ErrInvalidPlan
	}
	if !plan.Terminal() && !plan.ExpiresAt.After(s.now().UTC()) {
		plan.State = Expired
		plan.UpdatedAt = s.now().UTC()
		_, _ = s.store.Save(ctx, plan)
	}
	return publicPlan(plan), nil
}

func (s *Service) Execute(ctx context.Context, actor hosts.User, id, confirmationToken string) (Plan, error) {
	if s == nil || s.store == nil || s.gateway == nil || s.registry == nil {
		return Plan{}, ErrInvalidPlan
	}
	plan, err := s.store.Get(ctx, actor.ID, strings.TrimSpace(id))
	if err != nil {
		return Plan{}, err
	}
	if plan.Goal.UserID != actor.ID {
		return Plan{}, ErrDenied
	}
	if plan.Digest == "" || plan.Digest != digest(plan) {
		return Plan{}, ErrInvalidPlan
	}
	if plan.ExpiresAt.Before(s.now().UTC()) {
		plan.State = Expired
		plan.UpdatedAt = s.now().UTC()
		_, _ = s.store.Save(ctx, plan)
		return Plan{}, ErrExpired
	}
	if plan.Terminal() {
		return publicPlan(plan), nil
	}
	if plan.HasWrite() {
		// The authenticated Execute request is the explicit human confirmation.
		// A non-empty token remains accepted for older clients, but the opaque
		// plan token is never returned by publicPlan and is consumed below.
		if confirmationToken != "" && confirmationToken != plan.ConfirmationToken {
			return Plan{}, ErrConfirmation
		}
		if strings.TrimSpace(actor.Role) != "admin" {
			return Plan{}, ErrDenied
		}
	}
	lock := s.planLock(plan.PlanID)
	lock.Lock()
	defer lock.Unlock()
	if plan.State == Executing || plan.State == Verifying || plan.State == WaitingTask {
		return publicPlan(plan), nil
	}
	now := s.now().UTC()
	if plan.HasWrite() {
		plan.ConfirmedAt = &now
	}
	previousVersion := plan.Version
	plan.Version++
	plan.State = Executing
	plan.UpdatedAt = now
	// Clear the one-shot plan token before persisting the claim. The database
	// CAS makes this durable across processes and prevents a replay from
	// entering execution after another worker has claimed the plan.
	plan.ConfirmationToken = ""
	var claimErr error
	if claimant, ok := s.store.(ClaimStore); ok {
		_, claimErr = claimant.Claim(ctx, actor.ID, plan.PlanID, previousVersion, plan)
	} else {
		_, claimErr = s.store.Save(ctx, plan)
	}
	if claimErr != nil {
		if errors.Is(claimErr, ErrInvalidState) {
			latest, getErr := s.store.Get(ctx, actor.ID, plan.PlanID)
			if getErr == nil && latest.Terminal() {
				return publicPlan(latest), nil
			}
		}
		return Plan{}, claimErr
	}
	// Reads may run concurrently, but never more than four at a time. Writes
	// stay in plan order and are never retried implicitly.
	readIndexes := []int{}
	for i := range plan.Steps {
		if plan.Steps[i].ReadOnly {
			readIndexes = append(readIndexes, i)
		}
	}
	if len(readIndexes) > 0 {
		s.executeReads(ctx, actor, &plan, readIndexes)
	}
	for i := range plan.Steps {
		if plan.Steps[i].ReadOnly {
			continue
		}
		s.executeStep(ctx, actor, &plan, i)
	}
	summarize(&plan)
	plan.UpdatedAt = s.now().UTC()
	if _, err := s.store.Save(ctx, plan); err != nil {
		return Plan{}, err
	}
	outcome := "success"
	if plan.State == Failed || plan.State == PartialSuccess {
		outcome = "failed"
	}
	s.record(ctx, actor, "ai.ops.execute", plan.PlanID, outcome, "AI Ops plan executed")
	return publicPlan(plan), nil
}

func (s *Service) executeReads(ctx context.Context, actor hosts.User, plan *Plan, indexes []int) {
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, index := range indexes {
		index := index
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			s.executeStep(ctx, actor, plan, index)
		}()
	}
	wg.Wait()
}

func (s *Service) executeStep(ctx context.Context, actor hosts.User, plan *Plan, index int) {
	step := &plan.Steps[index]
	tool, _, toolErr := s.registry.Tool(step.Tool)
	if toolErr != nil || (s.readiness != nil && !s.readiness.ToolAvailable(ctx, actor.ID, actor.Role, step.TargetHostID, tool)) {
		step.Status, step.ErrorCode, step.ErrorMessage, step.Evidence, step.Recovery = "FAILED", "CAPABILITY_UNAVAILABLE", "capability is no longer ready", Unknown, Manual
		return
	}
	var result any
	var err error
	user := mcp.User{ID: actor.ID, Username: actor.ID, Role: actor.Role}
	if step.ReadOnly {
		result, err = s.gateway.Invoke(ctx, user, step.TargetHostID, step.Tool, cloneMap(step.Arguments))
	} else {
		result, err = s.gateway.Confirm(ctx, user, step.ConfirmationToken)
		if errors.Is(err, mcp.ErrConfirmation) {
			// The MCP gateway keeps short-lived capabilities in memory. If the
			// panel restarted after the plan was persisted, re-issue the same
			// server-side capability from the persisted, digest-bound step and
			// immediately consume it. No client token or raw arguments cross the
			// API boundary.
			confirmation, planErr := s.gateway.Plan(ctx, user, step.TargetHostID, step.Tool, cloneMap(step.Arguments))
			if planErr == nil && confirmation.Tool == step.Tool && confirmation.HostID == step.TargetHostID {
				step.ConfirmationToken = confirmation.Token
				result, err = s.gateway.Confirm(ctx, user, confirmation.Token)
			}
		}
	}
	if err != nil {
		step.Status = "FAILED"
		step.ErrorCode = mcp.ErrorCode(err)
		step.ErrorMessage = safeError(err)
		step.Evidence = Unknown
		step.Recovery = Manual
		return
	}
	step.Result = result
	if pending, taskID := pendingTask(result); pending {
		step.Status, step.TaskBacked, step.TaskID, step.Evidence = "WAITING_TASK", true, taskID, Unknown
		return
	}
	if !step.ReadOnly && !verifiedResult(result) {
		step.Status, step.ErrorCode, step.Evidence, step.Recovery = "FAILED", "VERIFY_FAILED", Unknown, Manual
		return
	}
	step.Status = "SUCCESS"
	step.Evidence = Observed
}

func (s *Service) Observe(ctx context.Context, actor hosts.User, id string) (Plan, error) {
	plan, err := s.store.Get(ctx, actor.ID, strings.TrimSpace(id))
	if err != nil {
		return Plan{}, err
	}
	if plan.Goal.UserID != actor.ID {
		return Plan{}, ErrDenied
	}
	if plan.Digest == "" || plan.Digest != digest(plan) {
		return Plan{}, ErrInvalidPlan
	}
	if !plan.Terminal() && !plan.ExpiresAt.After(s.now().UTC()) {
		plan.State = Expired
		plan.UpdatedAt = s.now().UTC()
		_, _ = s.store.Save(ctx, plan)
		return publicPlan(plan), ErrExpired
	}
	if plan.State != WaitingTask || s.tasks == nil {
		return publicPlan(plan), nil
	}
	for i := range plan.Steps {
		step := &plan.Steps[i]
		if step.TaskID == "" || step.Status != "WAITING_TASK" {
			continue
		}
		task, taskErr := s.tasks.Get(ctx, actor.ID, actor.Role, step.TaskID)
		if taskErr != nil {
			step.ErrorCode, step.ErrorMessage, step.Evidence = "TASK_UNAVAILABLE", "task status unavailable", Unknown
			continue
		}
		switch task.Status {
		case taskcenter.Success:
			// A task reaching success is not enough. When the plan carries a
			// server-validated read-only verifier, execute it now; otherwise keep
			// the plan in VERIFYING until an explicit verifier is supplied.
			if step.Verification == "" {
				step.Status, step.Evidence, step.ErrorCode = "VERIFYING", Unknown, "VERIFICATION_REQUIRED"
				continue
			}
			verificationTool, _, verificationErr := s.registry.Tool(step.Verification)
			if verificationErr != nil || !verificationTool.ReadOnly || (s.readiness != nil && !s.readiness.ToolAvailable(ctx, actor.ID, actor.Role, step.TargetHostID, verificationTool)) {
				step.Status, step.Evidence, step.ErrorCode, step.Recovery = "FAILED", Unknown, "VERIFICATION_UNAVAILABLE", Manual
				continue
			}
			verificationArguments := step.VerificationArguments
			if verificationArguments == nil {
				// Plans persisted before verificationArguments was introduced used
				// the action arguments for their verifier.
				verificationArguments = step.Arguments
			}
			verification, invokeErr := s.gateway.Invoke(ctx, mcp.User{ID: actor.ID, Username: actor.ID, Role: actor.Role}, step.TargetHostID, step.Verification, cloneMap(verificationArguments))
			if invokeErr != nil || !verifiedResult(verification) {
				step.Status, step.Evidence, step.ErrorCode, step.Recovery = "FAILED", Unknown, "VERIFY_FAILED", Manual
				continue
			}
			step.Result = map[string]any{"task": step.Result, "verification": verification}
			step.Status, step.Evidence, step.ErrorCode = "SUCCESS", Observed, ""
		case taskcenter.Failed, taskcenter.Cancelled, taskcenter.Interrupted:
			step.Status, step.Evidence, step.ErrorCode, step.Recovery = "FAILED", Unknown, "TASK_FAILED", Manual
		}
	}
	summarize(&plan)
	plan.UpdatedAt = s.now().UTC()
	_, err = s.store.Save(ctx, plan)
	return publicPlan(plan), err
}

func (s *Service) Cancel(ctx context.Context, actor hosts.User, id string) (Plan, error) {
	plan, err := s.store.Get(ctx, actor.ID, strings.TrimSpace(id))
	if err != nil {
		return Plan{}, err
	}
	if plan.Goal.UserID != actor.ID {
		return Plan{}, ErrDenied
	}
	if plan.Digest == "" || plan.Digest != digest(plan) {
		return Plan{}, ErrInvalidPlan
	}
	if plan.State == WaitingTask {
		return publicPlan(plan), ErrTaskAccepted
	}
	if plan.Terminal() {
		return publicPlan(plan), nil
	}
	plan.State, plan.UpdatedAt = Canceled, s.now().UTC()
	for i := range plan.Steps {
		if plan.Steps[i].Status == "PENDING" {
			plan.Steps[i].Status = "CANCELED"
			plan.Steps[i].Evidence = Unknown
		}
	}
	_, err = s.store.Save(ctx, plan)
	if err == nil {
		s.record(ctx, actor, "ai.ops.cancel", plan.PlanID, "success", "AI Ops plan canceled")
	}
	return publicPlan(plan), err
}

func (s *Service) planLock(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if item := s.locks[id]; item != nil {
		return item
	}
	item := &sync.Mutex{}
	s.locks[id] = item
	return item
}

func summarize(plan *Plan) {
	observed, unknown, failed, waiting, verifying, success := 0, 0, 0, 0, 0, 0
	plan.Report = OpsReport{}
	for _, step := range plan.Steps {
		switch step.Evidence {
		case Observed:
			observed++
			plan.Report.Observed = append(plan.Report.Observed, step.StepID)
		default:
			unknown++
			plan.Report.Unknown = append(plan.Report.Unknown, step.StepID)
		}
		if step.Status == "FAILED" {
			failed++
			plan.Report.Errors = append(plan.Report.Errors, step.ErrorCode)
		}
		if step.Status == "WAITING_TASK" {
			waiting++
		}
		if step.Status == "VERIFYING" {
			verifying++
		}
		if step.Status == "SUCCESS" {
			success++
		}
	}
	if waiting > 0 {
		plan.State = WaitingTask
	} else if verifying > 0 {
		plan.State = Verifying
	} else if failed > 0 && success > 0 {
		plan.State = PartialSuccess
	} else if failed > 0 {
		plan.State = Failed
	} else if unknown > 0 && plan.HasWrite() {
		plan.State = Verifying
	} else if observed == len(plan.Steps) {
		plan.State = Success
	}
}

func publicPlan(plan Plan) Plan {
	copyPlan := plan
	copyPlan.ConfirmationToken = ""
	copyPlan.Steps = append([]Step(nil), plan.Steps...)
	for i := range copyPlan.Steps {
		copyPlan.Steps[i].ConfirmationToken = ""
		copyPlan.Steps[i].Arguments = cloneOptionalMap(copyPlan.Steps[i].Arguments)
		copyPlan.Steps[i].VerificationArguments = cloneOptionalMap(copyPlan.Steps[i].VerificationArguments)
	}
	return copyPlan
}

func digest(plan Plan) string {
	copyPlan := plan
	copyPlan.Digest = ""
	// Version is persistence metadata and changes on each durable state
	// transition. It must not invalidate the user-approved plan contents.
	copyPlan.Version = 0
	copyPlan.ConfirmationToken = ""
	copyPlan.State = ""
	copyPlan.ConfirmedAt = nil
	copyPlan.Report = OpsReport{}
	copyPlan.UpdatedAt = time.Time{}
	copyPlan.Steps = append([]Step(nil), plan.Steps...)
	for i := range copyPlan.Steps {
		copyPlan.Steps[i].ConfirmationToken = ""
		copyPlan.Steps[i].Result = nil
		copyPlan.Steps[i].Status = ""
		copyPlan.Steps[i].Evidence = ""
		copyPlan.Steps[i].TaskBacked = false
		copyPlan.Steps[i].TaskID = ""
		copyPlan.Steps[i].ErrorCode = ""
		copyPlan.Steps[i].ErrorMessage = ""
		copyPlan.Steps[i].Recovery = ""
	}
	data, _ := json.Marshal(copyPlan)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func (s *Service) record(ctx context.Context, actor hosts.User, action, target, outcome, message string) {
	audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: actor.ID, Username: actor.ID, Role: actor.Role, Action: action, Target: target, Outcome: outcome, Message: message})
}

func requiresHost(permission string) bool {
	p := strings.ToLower(strings.TrimSpace(permission))
	return strings.HasPrefix(p, "host.")
}
func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	sort.Strings(result)
	return result
}
func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
func cloneMap(input map[string]any) map[string]any {
	result := map[string]any{}
	for key, value := range input {
		result[key] = value
	}
	return result
}
func cloneOptionalMap(input map[string]any) map[string]any {
	if input == nil {
		return nil
	}
	return cloneMap(input)
}
func pendingTask(result any) (bool, string) {
	item, ok := result.(map[string]any)
	if !ok {
		return false, ""
	}
	pending, _ := item["pending"].(bool)
	taskID, _ := item["taskId"].(string)
	return pending && strings.TrimSpace(taskID) != "", taskID
}
func verifiedResult(result any) bool {
	item, ok := result.(map[string]any)
	if !ok {
		return false
	}
	value, _ := item["verified"].(bool)
	return value
}
func safeError(err error) string {
	if err == nil {
		return ""
	}
	text := strings.TrimSpace(err.Error())
	if len(text) > 180 {
		text = text[:180]
	}
	if strings.Contains(strings.ToLower(text), "secret") || strings.Contains(strings.ToLower(text), "token") {
		return "operation failed"
	}
	return fmt.Sprintf("%s", text)
}
