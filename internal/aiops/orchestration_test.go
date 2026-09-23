package aiops

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	_ "modernc.org/sqlite"
)

type memoryPlanStore struct {
	mu    sync.Mutex
	items map[string]Plan
}

func (s *memoryPlanStore) Claim(_ context.Context, userID, id string, expectedVersion int, plan Plan) (Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[id]
	if !ok || item.Goal.UserID != userID {
		return Plan{}, ErrNotFound
	}
	if item.Version != expectedVersion {
		return Plan{}, ErrInvalidState
	}
	s.items[id] = plan
	return plan, nil
}

func newMemoryPlanStore() *memoryPlanStore { return &memoryPlanStore{items: map[string]Plan{}} }
func (s *memoryPlanStore) Create(_ context.Context, plan Plan) (Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[plan.PlanID] = plan
	return plan, nil
}
func (s *memoryPlanStore) Get(_ context.Context, userID, id string) (Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[id]
	if !ok {
		return Plan{}, ErrNotFound
	}
	if item.Goal.UserID != userID {
		return Plan{}, ErrDenied
	}
	return item, nil
}
func (s *memoryPlanStore) Save(_ context.Context, plan Plan) (Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[plan.PlanID]; !ok {
		return Plan{}, ErrNotFound
	}
	s.items[plan.PlanID] = plan
	return plan, nil
}

type fakeRegistry struct{ tools map[string]mcp.ToolDefinition }

func (r fakeRegistry) Tool(name string) (mcp.ToolDefinition, mcp.Connector, error) {
	tool, ok := r.tools[name]
	if !ok {
		return mcp.ToolDefinition{}, nil, mcp.ErrToolMissing
	}
	return tool, nil, nil
}

type fakeGateway struct {
	calls      int
	invokeTool string
	invokeHost string
	invokeArgs map[string]any
}

func (g *fakeGateway) Plan(context.Context, mcp.User, string, string, map[string]any) (mcp.ConfirmationPlan, error) {
	return mcp.ConfirmationPlan{Token: "step-confirm", Tool: "service.restart", HostID: "host-1", Risk: "L2", ExpiresAt: time.Now().Add(time.Minute)}, nil
}
func (g *fakeGateway) Confirm(context.Context, mcp.User, string) (any, error) {
	g.calls++
	return map[string]any{"verified": true}, nil
}

func (g *fakeGateway) Invoke(_ context.Context, _ mcp.User, hostID, tool string, arguments map[string]any) (any, error) {
	g.invokeTool, g.invokeHost, g.invokeArgs = tool, hostID, cloneMap(arguments)
	return map[string]any{"observed": true, "verified": true}, nil
}

type pendingGateway struct{ fakeGateway }

func (g *pendingGateway) Confirm(context.Context, mcp.User, string) (any, error) {
	return map[string]any{"pending": true, "taskId": "task-1"}, nil
}

type fakeTaskReader struct{ status string }

func (r fakeTaskReader) Get(context.Context, string, string, string) (taskcenter.Task, error) {
	return taskcenter.Task{ID: "task-1", Status: taskcenter.Status(r.status)}, nil
}

func testService() (*Service, *fakeGateway) {
	store := newMemoryPlanStore()
	gw := &fakeGateway{}
	reg := fakeRegistry{tools: map[string]mcp.ToolDefinition{
		"host.info":       {Name: "host.info", ReadOnly: true, HostRequired: true, Permission: "host.read", InputSchema: mcp.Schema{Type: "object", Properties: map[string]mcp.SchemaProperty{}}},
		"service.restart": {Name: "service.restart", ReadOnly: false, HostRequired: true, Permission: "host.write", Risk: "L2"},
	}}
	return NewService(Config{Store: store, Registry: reg, Gateway: gw, Now: func() time.Time { return time.Unix(100, 0) }}), gw
}

func TestPlanRejectsWriteWithoutExplicitHost(t *testing.T) {
	service, _ := testService()
	_, err := service.Plan(context.Background(), hosts.User{ID: "u1", Role: "admin"}, PlanInput{Goal: Goal{Intent: "restart", TargetType: "service"}, Steps: []Step{{Tool: "service.restart", Arguments: map[string]any{"service": "nginx"}}}})
	if !errors.Is(err, ErrTargetRequired) {
		t.Fatalf("expected explicit host rejection, got %v", err)
	}
}

func TestPlanExecuteRequiresBoundConfirmationAndVerifiesWrite(t *testing.T) {
	service, gateway := testService()
	plan, err := service.Plan(context.Background(), hosts.User{ID: "u1", Role: "admin"}, PlanInput{Goal: Goal{Intent: "restart", TargetType: "service", HostIDs: []string{"host-1"}}, Steps: []Step{{Tool: "service.restart", Arguments: map[string]any{"service": "nginx"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.State != WaitingConfirmation || plan.ConfirmationToken != "" {
		t.Fatalf("expected confirmation state: %#v", plan)
	}
	if _, err := service.Execute(context.Background(), hosts.User{ID: "u1", Role: "admin"}, plan.PlanID, "old-token"); !errors.Is(err, ErrConfirmation) {
		t.Fatalf("expected confirmation binding, got %v", err)
	}
	result, err := service.Execute(context.Background(), hosts.User{ID: "u1", Role: "admin"}, plan.PlanID, "")
	if err != nil {
		t.Fatal(err)
	}
	if result.State != Success || gateway.calls != 1 {
		t.Fatalf("expected verified success and one call: %#v calls=%d", result, gateway.calls)
	}
	second, err := service.Execute(context.Background(), hosts.User{ID: "u1", Role: "admin"}, plan.PlanID, plan.ConfirmationToken)
	if err != nil || second.State != Success || gateway.calls != 1 {
		t.Fatalf("expected idempotent terminal read: %#v calls=%d err=%v", second, gateway.calls, err)
	}
}

func TestPublicPlanDoesNotExposeConfirmationToken(t *testing.T) {
	service, _ := testService()
	plan, err := service.Plan(context.Background(), hosts.User{ID: "u1", Role: "admin"}, PlanInput{Goal: Goal{Intent: "restart", TargetType: "service", HostIDs: []string{"host-1"}}, Steps: []Step{{Tool: "service.restart"}}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.ConfirmationToken != "" || plan.Steps[0].ConfirmationToken != "" {
		t.Fatalf("public plan leaked confirmation material: %#v", plan)
	}
	body, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) == "" || bytes.Contains(body, []byte("confirmationToken")) {
		t.Fatalf("public plan JSON leaked confirmation material: %s", body)
	}
}

func TestPlanOwnershipAndExpiryAreEnforced(t *testing.T) {
	service, _ := testService()
	plan, err := service.Plan(context.Background(), hosts.User{ID: "u1", Role: "member"}, PlanInput{Goal: Goal{Intent: "inspect", TargetType: "host", HostIDs: []string{"host-1"}}, Steps: []Step{{Tool: "host.info"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(context.Background(), hosts.User{ID: "u2", Role: "member"}, plan.PlanID); !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrDenied) {
		t.Fatalf("expected owner isolation, got %v", err)
	}
	service.now = func() time.Time { return time.Unix(1000, 0) }
	if _, err := service.Execute(context.Background(), hosts.User{ID: "u1", Role: "member"}, plan.PlanID, ""); !errors.Is(err, ErrExpired) {
		t.Fatalf("expected expiry, got %v", err)
	}
	service.now = func() time.Time { return time.Unix(100, 0) }
	observePlan, err := service.Plan(context.Background(), hosts.User{ID: "u1", Role: "member"}, PlanInput{Goal: Goal{Intent: "inspect", TargetType: "host", HostIDs: []string{"host-1"}}, Steps: []Step{{Tool: "host.info"}}})
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Unix(1000, 0) }
	if _, err := service.Observe(context.Background(), hosts.User{ID: "u1", Role: "member"}, observePlan.PlanID); !errors.Is(err, ErrExpired) {
		t.Fatalf("expected observe expiry, got %v", err)
	}
}

func TestSQLitePlanStorePersistsOwnerAndVersionedPayload(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewPlanStore(db)
	if err := EnsurePlanSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(100, 0).UTC()
	plan := Plan{PlanID: "plan-1", Goal: Goal{GoalID: "goal-1", UserID: "user-1", Intent: "inspect", TargetType: "host", CreatedAt: now}, Version: 1, Digest: "digest", State: Ready, ExpiresAt: now.Add(time.Minute), CreatedAt: now, UpdatedAt: now}
	if _, err := store.Create(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Get(context.Background(), "user-1", "plan-1")
	if err != nil || loaded.Digest != "digest" || loaded.Goal.UserID != "user-1" {
		t.Fatalf("unexpected persisted plan: %#v err=%v", loaded, err)
	}
	loaded.Version = 2
	if _, err := store.Save(context.Background(), loaded); err != nil {
		t.Fatal(err)
	}
	if loadedAgain, err := store.Get(context.Background(), "user-1", "plan-1"); err != nil || loadedAgain.Version != 2 {
		t.Fatalf("expected versioned update: %#v err=%v", loadedAgain, err)
	}
}

func TestSQLitePlanStorePersistsStepConfirmationToken(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewPlanStore(db)
	if err := EnsurePlanSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(100, 0).UTC()
	plan := Plan{
		PlanID:    "plan-token",
		Goal:      Goal{GoalID: "goal-token", UserID: "user-token", Intent: "restart", TargetType: "service", CreatedAt: now},
		Version:   1,
		State:     Ready,
		Steps:     []Step{{StepID: "step-token", Tool: "service.restart", ConfirmationToken: "opaque-step-token"}},
		ExpiresAt: now.Add(time.Minute), CreatedAt: now, UpdatedAt: now,
	}
	if _, err := store.Create(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Get(context.Background(), "user-token", "plan-token")
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Steps[0].ConfirmationToken; got != "opaque-step-token" {
		t.Fatalf("step confirmation token was not persisted: %q", got)
	}
}

func TestAcceptedTaskNeverBecomesSuccessWithoutVerification(t *testing.T) {
	service, _ := testService()
	pending := &pendingGateway{}
	service.gateway = pending
	service.tasks = fakeTaskReader{status: string(taskcenter.Success)}
	plan, err := service.Plan(context.Background(), hosts.User{ID: "u1", Role: "admin"}, PlanInput{Goal: Goal{Intent: "restart", TargetType: "service", HostIDs: []string{"host-1"}}, Steps: []Step{{Tool: "service.restart", Arguments: map[string]any{"service": "nginx"}}}})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.Execute(context.Background(), hosts.User{ID: "u1", Role: "admin"}, plan.PlanID, plan.ConfirmationToken)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.State != WaitingTask {
		t.Fatalf("accepted task must remain waiting: %#v", accepted)
	}
	observed, err := service.Observe(context.Background(), hosts.User{ID: "u1", Role: "admin"}, plan.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	if observed.State != Verifying || observed.Steps[0].Status != "VERIFYING" {
		t.Fatalf("task success must still require verification: %#v", observed)
	}
}

func TestAcceptedTaskRunsValidatedReadOnlyVerifier(t *testing.T) {
	service, _ := testService()
	pending := &pendingGateway{}
	service.gateway = pending
	service.tasks = fakeTaskReader{status: string(taskcenter.Success)}
	plan, err := service.Plan(context.Background(), hosts.User{ID: "u1", Role: "admin"}, PlanInput{Goal: Goal{Intent: "restart", TargetType: "service", HostIDs: []string{"host-1"}}, Steps: []Step{{Tool: "service.restart", Verification: "host.info", Arguments: map[string]any{"service": "nginx"}}}})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.Execute(context.Background(), hosts.User{ID: "u1", Role: "admin"}, plan.PlanID, plan.ConfirmationToken)
	if err != nil || accepted.State != WaitingTask {
		t.Fatalf("expected accepted task: %#v err=%v", accepted, err)
	}
	verified, err := service.Observe(context.Background(), hosts.User{ID: "u1", Role: "admin"}, plan.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	if verified.State != Success || verified.Steps[0].Status != "SUCCESS" || verified.Steps[0].Evidence != Observed {
		t.Fatalf("expected verified success: %#v", verified)
	}
}

func TestAcceptedTaskUsesSeparateValidatedVerifierArguments(t *testing.T) {
	service, _ := testService()
	service.registry = fakeRegistry{tools: map[string]mcp.ToolDefinition{
		"service.restart":       {Name: "service.restart", ReadOnly: false, HostRequired: true, Permission: "host.write", Risk: "L2"},
		"docker.container.list": {Name: "docker.container.list", ReadOnly: true, HostRequired: true, Permission: "host.read", InputSchema: mcp.Schema{Type: "object", Properties: map[string]mcp.SchemaProperty{"containerName": {Type: "string"}}}},
	}}
	pending := &pendingGateway{}
	service.gateway = pending
	service.tasks = fakeTaskReader{status: string(taskcenter.Success)}
	plan, err := service.Plan(context.Background(), hosts.User{ID: "u1", Role: "admin"}, PlanInput{
		Goal:  Goal{Intent: "create acceptance container", TargetType: "docker", HostIDs: []string{"host-1"}},
		Steps: []Step{{Tool: "service.restart", Arguments: map[string]any{"service": "nginx"}, Verification: "docker.container.list", VerificationArguments: map[string]any{"containerName": "server-panel-acceptance-ai-check"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.Execute(context.Background(), hosts.User{ID: "u1", Role: "admin"}, plan.PlanID, plan.ConfirmationToken)
	if err != nil || accepted.State != WaitingTask {
		t.Fatalf("expected accepted task: %#v err=%v", accepted, err)
	}
	verified, err := service.Observe(context.Background(), hosts.User{ID: "u1", Role: "admin"}, plan.PlanID)
	if err != nil || verified.State != Success {
		t.Fatalf("expected task to complete after independent verification: %#v err=%v", verified, err)
	}
	if pending.invokeTool != "docker.container.list" || pending.invokeHost != "host-1" || pending.invokeArgs["containerName"] != "server-panel-acceptance-ai-check" {
		t.Fatalf("verifier did not receive its own arguments: tool=%q host=%q args=%#v", pending.invokeTool, pending.invokeHost, pending.invokeArgs)
	}
}

func TestPlanRejectsInvalidVerifierArguments(t *testing.T) {
	service, _ := testService()
	service.registry = fakeRegistry{tools: map[string]mcp.ToolDefinition{
		"service.restart":       {Name: "service.restart", ReadOnly: false, HostRequired: true, Permission: "host.write", Risk: "L2"},
		"docker.container.list": {Name: "docker.container.list", ReadOnly: true, HostRequired: true, Permission: "host.read", InputSchema: mcp.Schema{Type: "object", Properties: map[string]mcp.SchemaProperty{"containerName": {Type: "string"}}}},
	}}
	_, err := service.Plan(context.Background(), hosts.User{ID: "u1", Role: "admin"}, PlanInput{
		Goal:  Goal{Intent: "create acceptance container", TargetType: "docker", HostIDs: []string{"host-1"}},
		Steps: []Step{{Tool: "service.restart", Arguments: map[string]any{"service": "nginx"}, Verification: "docker.container.list", VerificationArguments: map[string]any{"containerId": "arbitrary"}}},
	})
	if !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("expected invalid verifier arguments to be rejected, got %v", err)
	}
}

func TestPlanInfersOnlySharedVerifierArguments(t *testing.T) {
	service, _ := testService()
	service.registry = fakeRegistry{tools: map[string]mcp.ToolDefinition{
		"service.restart":       {Name: "service.restart", ReadOnly: false, HostRequired: true, Permission: "host.write", Risk: "L2"},
		"docker.container.list": {Name: "docker.container.list", ReadOnly: true, HostRequired: true, Permission: "host.read", InputSchema: mcp.Schema{Type: "object", Properties: map[string]mcp.SchemaProperty{"containerName": {Type: "string"}}}},
	}}
	plan, err := service.Plan(context.Background(), hosts.User{ID: "u1", Role: "admin"}, PlanInput{
		Goal:  Goal{Intent: "create acceptance container", TargetType: "docker", HostIDs: []string{"host-1"}},
		Steps: []Step{{Tool: "service.restart", Arguments: map[string]any{"service": "nginx", "containerName": "server-panel-acceptance-ai-check", "imageRef": "busybox"}, Verification: "docker.container.list"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	args := plan.Steps[0].VerificationArguments
	if len(args) != 1 || args["containerName"] != "server-panel-acceptance-ai-check" {
		t.Fatalf("verifier arguments should contain only fields accepted by its schema: %#v", args)
	}
}
