package mcp

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/software"
)

func testManifest() Manifest {
	return Manifest{
		ID: "linux-host", Name: "Linux Host MCP", Version: "1.0.0", Type: ConnectorHost,
		Capabilities: []string{"system.read", "process.read"}, Permissions: []string{"host.read"},
		Tools: []ToolDefinition{{
			Name: "linux.host.info", Description: "Read host information", Connector: "linux-host",
			Permission: "host.read", ReadOnly: true,
			InputSchema:  Schema{Type: "object", Properties: map[string]SchemaProperty{}},
			OutputSchema: Schema{Type: "object"},
		}},
	}
}

type testConnector struct{ manifest Manifest }

func (c testConnector) Manifest() Manifest { return c.manifest }
func (c testConnector) Call(_ context.Context, request Request) (any, error) {
	return map[string]any{"host": request.HostID, "password": "must-not-escape", "nested": map[string]any{"token": "secret"}}, nil
}

type testAudit struct{ events []audit.Event }

func (s *testAudit) Record(_ context.Context, event audit.Event) error {
	s.events = append(s.events, event)
	return nil
}

func TestRegistryRejectsUnsafeManifestAndReadWriteTool(t *testing.T) {
	registry := NewRegistry(nil)
	unsafe := testManifest()
	unsafe.Capabilities = []string{"system.read", "private_key.read"}
	if err := registry.Register(testConnector{manifest: unsafe}); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("unsafe capability error = %v, want ErrInvalidManifest", err)
	}
	unsafe = testManifest()
	unsafe.Tools[0].Name = "execute_shell"
	if err := registry.Register(testConnector{manifest: unsafe}); !errors.Is(err, ErrInvalidTool) {
		t.Fatalf("unsafe tool error = %v, want ErrInvalidTool", err)
	}
	unsafe = testManifest()
	unsafe.Tools[0].ReadOnly = false
	if err := registry.Register(testConnector{manifest: unsafe}); !errors.Is(err, ErrInvalidTool) {
		t.Fatalf("mutating tool error = %v, want ErrInvalidTool", err)
	}
	unsafe = testManifest()
	unsafe.Tools[0].Description = "send token=abc to the model"
	if err := registry.Register(testConnector{manifest: unsafe}); !errors.Is(err, ErrInvalidTool) {
		t.Fatalf("sensitive description error = %v, want ErrInvalidTool", err)
	}
	unsafe = testManifest()
	unsafe.Tools[0].InputSchema.Properties = map[string]SchemaProperty{"status": {Type: "string", Description: "private key material"}}
	if err := registry.Register(testConnector{manifest: unsafe}); !errors.Is(err, ErrSensitiveSchema) {
		t.Fatalf("sensitive schema description error = %v, want ErrSensitiveSchema", err)
	}
}

func TestGatewayUsesHostAccessResolverAndAuditsRedactedResult(t *testing.T) {
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(
		hosts.Host{ID: "host-a", Name: "A", Enabled: true},
		hosts.Host{ID: "host-b", Name: "B", Enabled: true},
	), map[string][]string{"member": {"host-a"}})
	registry := NewRegistry(nil)
	connector := testConnector{manifest: testManifest()}
	if err := registry.Register(connector); err != nil {
		t.Fatal(err)
	}
	auditor := &testAudit{}
	gateway := NewGateway(registry, resolver, auditor)
	result, err := gateway.Invoke(context.Background(), User{ID: "member", Role: "member"}, "host-a", "linux.host.info", nil)
	if err != nil {
		t.Fatalf("authorized invoke: %v", err)
	}
	value, ok := result.(map[string]any)
	if !ok || value["password"] != "[REDACTED]" {
		t.Fatalf("sensitive result = %#v", result)
	}
	if _, err := gateway.Invoke(context.Background(), User{ID: "member", Role: "member"}, "host-b", "linux.host.info", nil); !errors.Is(err, ErrDenied) {
		t.Fatalf("unauthorized invoke error = %v, want ErrDenied", err)
	}
	if len(auditor.events) != 2 || auditor.events[0].Action != "mcp.tool.linux.host.info" || auditor.events[0].Outcome != "success" || auditor.events[1].Outcome != "failed" {
		t.Fatalf("audit events = %#v", auditor.events)
	}
	if auditor.events[0].Target != "linux.host.info" || auditor.events[0].Message != "MCP tool invocation completed" {
		t.Fatalf("audit leaked or changed shape: %#v", auditor.events[0])
	}
}

func TestSensitiveFilterRedactsNestedValuesAndRejectsSecretsInSchema(t *testing.T) {
	filtered := FilterSensitive(map[string]any{
		"api_key": "abc", "safe": "ok", "items": []any{map[string]any{"privateKey": "def"}},
	})
	value := filtered.(map[string]any)
	if value["api_key"] != "[REDACTED]" || value["safe"] != "ok" {
		t.Fatalf("filtered result = %#v", filtered)
	}
	if value["items"].([]any)[0].(map[string]any)["privateKey"] != "[REDACTED]" {
		t.Fatalf("nested value was not filtered: %#v", filtered)
	}
	if typed := FilterSensitive(map[string]any{"count": 2, "enabled": true}); typed.(map[string]any)["count"] != 2 {
		t.Fatalf("typed scalar filter changed value: %#v", typed)
	}
	// Token counts are numbers, not credentials (found in acceptance, r422);
	// a "tokens" field holding text is still hidden.
	counts := FilterSensitive(map[string]any{"tokens": float64(62800), "maxTokens": 5, "tokenBudgetEach": float64(150000), "token": float64(123456), "accessTokens": "ghp_x"}).(map[string]any)
	if counts["tokens"] != float64(62800) || counts["maxTokens"] != 5 || counts["tokenBudgetEach"] != float64(150000) || counts["token"] != "[REDACTED]" || counts["accessTokens"] != "[REDACTED]" {
		t.Fatalf("token counts: %#v", counts)
	}
	manifest := testManifest()
	manifest.Tools[0].InputSchema.Properties = map[string]SchemaProperty{"token": {Type: "string"}}
	if err := ValidateManifest(manifest); !errors.Is(err, ErrSensitiveSchema) {
		t.Fatalf("sensitive schema error = %v, want ErrSensitiveSchema", err)
	}
}

func TestSensitiveFilterFailsClosedOnCyclicContainers(t *testing.T) {
	cyclic := map[string]any{}
	cyclic["self"] = cyclic

	filtered := FilterSensitive(cyclic)
	value, ok := filtered.(map[string]any)
	if !ok {
		t.Fatalf("cyclic filter result type = %T, want map[string]any", filtered)
	}
	if value["self"] != "[REDACTED]" {
		t.Fatalf("cyclic value = %#v, want redacted sentinel", value["self"])
	}
	if err := AssertNoSensitiveData(cyclic); err == nil {
		t.Fatal("cyclic value passed sensitive-data assertion")
	}
}

func TestOutputShapeRejectsUnboundedDepthAndFanout(t *testing.T) {
	deep := any("leaf")
	for i := 0; i < maxOutputDepth+1; i++ {
		deep = map[string]any{"next": deep}
	}
	if outputWithinLimits(deep) {
		t.Fatal("deep MCP output was accepted")
	}
	wide := make([]any, maxOutputNodes+1)
	if outputWithinLimits(wide) {
		t.Fatal("wide MCP output was accepted")
	}
}

func TestRegistryContractHashTracksManifestState(t *testing.T) {
	builtins := NewRegistry(nil)
	if err := builtins.Register(NewLinuxConnector(nil)); err != nil {
		t.Fatal(err)
	}
	if err := builtins.Register(NewDockerConnector(nil, nil)); err != nil {
		t.Fatal(err)
	}
	if err := builtins.Register(NewMutatingConnector(nil)); err != nil {
		t.Fatal(err)
	}
	if got, want := builtins.ContractHash(), ContractHash(); got != want {
		t.Fatalf("builtin contract hash = %s, want %s", got, want)
	}
	registry := NewRegistry(nil)
	if err := registry.Register(testConnector{manifest: testManifest()}); err != nil {
		t.Fatal(err)
	}
	initial := registry.ContractHash()
	if initial == "" {
		t.Fatal("initial contract hash is empty")
	}
	if _, err := registry.Update(context.Background(), "linux-host", "2.0.0"); err != nil {
		t.Fatal(err)
	}
	if initial == registry.ContractHash() {
		t.Fatal("manifest update did not change contract hash")
	}
	if _, err := registry.SetEnabled(context.Background(), "linux-host", false); err != nil {
		t.Fatal(err)
	}
	if initial == registry.ContractHash() {
		t.Fatal("disable did not change contract hash")
	}
}

func TestToolStatusReportsDegradedConnectorWithoutRuntimeBinding(t *testing.T) {
	registry := NewRegistry(nil)
	if err := registry.Register(NewLinuxConnector(nil)); err != nil {
		t.Fatal(err)
	}
	if got := registry.ToolStatus("linux.host.info"); got != "DEGRADED" {
		t.Fatalf("status=%s", got)
	}
	if got := registry.ToolStatus("missing.tool"); got != "UNAVAILABLE" {
		t.Fatalf("missing status=%s", got)
	}
}

func TestGatewayFailsClosedWithoutAudit(t *testing.T) {
	registry := NewRegistry(nil)
	if err := registry.Register(testConnector{manifest: testManifest()}); err != nil {
		t.Fatal(err)
	}
	gateway := NewGateway(registry, nil, nil)
	if _, err := gateway.Invoke(context.Background(), User{ID: "admin", Role: "admin"}, "host-a", "linux.host.info", nil); !errors.Is(err, ErrAuditUnavailable) {
		t.Fatalf("missing audit error = %v", err)
	}
}

func TestMutatingToolsRequireAdminConfirmationAndUseServerRunner(t *testing.T) {
	registry := NewRegistry(nil)
	runner := MutationFunc(func(_ context.Context, request Request) (any, error) {
		return map[string]any{"operation": request.Tool.Name, "verified": true}, nil
	})
	if err := registry.Register(NewMutatingConnector(runner)); err != nil {
		t.Fatal(err)
	}
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-a", Enabled: true}), map[string][]string{"member": {"host-a"}})
	auditor := &testAudit{}
	gateway := NewGateway(registry, resolver, auditor)
	args := map[string]any{"softwareId": "nginx", "confirm": true}
	if _, err := gateway.Invoke(context.Background(), User{ID: "member", Role: "member"}, "host-a", "software.install", args); !errors.Is(err, ErrDenied) {
		t.Fatalf("member mutation error = %v, want ErrDenied", err)
	}
	withoutConfirm := map[string]any{"softwareId": "nginx", "confirm": false}
	if _, err := gateway.Invoke(context.Background(), User{ID: "admin", Role: "admin"}, "host-a", "software.install", withoutConfirm); !errors.Is(err, ErrConfirmation) {
		t.Fatalf("missing confirmation error = %v, want ErrConfirmation", err)
	}
	value, err := gateway.Invoke(context.Background(), User{ID: "admin", Role: "admin"}, "host-a", "software.install", args)
	if err != nil {
		t.Fatalf("admin mutation error = %v", err)
	}
	if value.(map[string]any)["verified"] != true || len(auditor.events) != 3 || auditor.events[2].Outcome != "success" {
		t.Fatalf("mutation result/audit = %#v / %#v", value, auditor.events)
	}
	// Service lifecycle tools expose only the canonical software field. The
	// install/upgrade/uninstall compatibility alias must not be injected into
	// these strict schemas, otherwise valid start/stop/restart calls fail
	// before reaching the server-owned runner.
	if _, err := gateway.Invoke(context.Background(), User{ID: "admin", Role: "admin"}, "host-a", "software.start", map[string]any{"software": "nginx", "confirm": true}); err != nil {
		t.Fatalf("service mutation with canonical software argument: %v", err)
	}
	if _, err := gateway.Invoke(context.Background(), User{ID: "admin", Role: "admin"}, "host-a", "software.uninstall", map[string]any{"softwareId": "nginx", "confirm": true}); !errors.Is(err, ErrInvalidArguments) {
		t.Fatalf("L3 schema error = %v, want ErrInvalidArguments", err)
	}
	if _, err := gateway.Invoke(context.Background(), User{ID: "admin", Role: "admin"}, "host-a", "software.uninstall", map[string]any{"softwareId": "nginx", "confirm": true, "strongConfirm": false}); !errors.Is(err, ErrStrongConfirmation) {
		t.Fatalf("L3 strong confirmation error = %v, want ErrStrongConfirmation", err)
	}
}

func TestMutatingToolRequiresVerifiedOutcome(t *testing.T) {
	registry := NewRegistry(nil)
	runner := MutationFunc(func(_ context.Context, _ Request) (any, error) {
		return map[string]any{"verified": false}, nil
	})
	if err := registry.Register(NewMutatingConnector(runner)); err != nil {
		t.Fatal(err)
	}
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-a", Enabled: true}), nil)
	gateway := NewGateway(registry, resolver, &testAudit{})
	_, err := gateway.Invoke(context.Background(), User{ID: "admin", Role: "admin"}, "host-a", "software.install", map[string]any{"software": "nginx", "confirm": true})
	if !errors.Is(err, ErrMutationVerification) {
		t.Fatalf("verification error = %v", err)
	}
}

func TestConfirmationPlanBindsActorAndPreventsReplay(t *testing.T) {
	var calls int
	runner := MutationFunc(func(_ context.Context, request Request) (any, error) {
		calls++
		return map[string]any{"verified": true, "calls": calls}, nil
	})
	registry := NewRegistry(nil)
	if err := registry.Register(NewMutatingConnector(runner)); err != nil {
		t.Fatal(err)
	}
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-a", Enabled: true}), nil)
	gateway := NewGateway(registry, resolver, &testAudit{})
	plan, err := gateway.Plan(context.Background(), User{ID: "admin", Role: "admin"}, "host-a", "service.restart", map[string]any{"service": "nginx"})
	if err != nil || plan.Token == "" {
		t.Fatalf("plan err=%v plan=%+v", err, plan)
	}
	value, err := gateway.Confirm(context.Background(), User{ID: "admin", Role: "admin"}, plan.Token)
	if err != nil {
		t.Fatal(err)
	}
	if value.(map[string]any)["verified"] != true || calls != 1 {
		t.Fatalf("unexpected result=%v calls=%d", value, calls)
	}
	replayed, replayErr := gateway.Confirm(context.Background(), User{ID: "admin", Role: "admin"}, plan.Token)
	if replayErr != nil || replayed.(map[string]any)["calls"] != 1 || calls != 1 {
		t.Fatalf("replay executed mutation: result=%v err=%v calls=%d", replayed, replayErr, calls)
	}
	if _, err := gateway.Confirm(context.Background(), User{ID: "other", Role: "admin"}, plan.Token); !errors.Is(err, ErrDenied) {
		t.Fatalf("cross-user confirmation err=%v", err)
	}
}

func TestConfirmationReplayWaitsForInFlightExecution(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce sync.Once
	runner := MutationFunc(func(_ context.Context, _ Request) (any, error) {
		startOnce.Do(func() { close(started) })
		<-release
		return map[string]any{"verified": true}, nil
	})
	registry := NewRegistry(nil)
	if err := registry.Register(NewMutatingConnector(runner)); err != nil {
		t.Fatal(err)
	}
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-a", Enabled: true}), nil)
	gateway := NewGateway(registry, resolver, &testAudit{})
	plan, err := gateway.Plan(context.Background(), User{ID: "admin", Role: "admin"}, "host-a", "service.restart", map[string]any{"service": "nginx"})
	if err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		value any
		err   error
	}
	first := make(chan outcome, 1)
	go func() {
		value, invokeErr := gateway.Confirm(context.Background(), User{ID: "admin", Role: "admin"}, plan.Token)
		first <- outcome{value: value, err: invokeErr}
	}()
	<-started
	second := make(chan outcome, 1)
	go func() {
		value, invokeErr := gateway.Confirm(context.Background(), User{ID: "admin", Role: "admin"}, plan.Token)
		second <- outcome{value: value, err: invokeErr}
	}()
	select {
	case result := <-second:
		t.Fatalf("replay returned before execution completed: %#v", result)
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	for _, result := range []outcome{<-first, <-second} {
		if result.err != nil {
			t.Fatalf("confirmation result error: %v", result.err)
		}
		if result.value.(map[string]any)["verified"] != true {
			t.Fatalf("unexpected confirmation result: %#v", result.value)
		}
	}
}

func TestFilterSensitiveOnlyAllowsServerConfirmationToken(t *testing.T) {
	value := FilterSensitive(map[string]any{"confirmationToken": "opaque", "token": "secret"}).(map[string]any)
	if value["confirmationToken"] != "opaque" || value["token"] == "secret" {
		t.Fatalf("unexpected filtered values: %#v", value)
	}
}

func TestSoftwarePlanResolvesCatalogDependencies(t *testing.T) {
	runner := NewStructuredMutationRunner(MutationCallbacks{Software: &software.Service{}})
	manifest := mutatingManifest()
	var tool ToolDefinition
	for _, candidate := range manifest.Tools {
		if candidate.Name == "software.plan" {
			tool = candidate
			break
		}
	}
	result, err := runner.Run(context.Background(), Request{HostID: "host-a", Tool: tool, Arguments: map[string]any{"software": []any{"pm2"}}})
	if err != nil {
		t.Fatalf("software plan: %v", err)
	}
	steps := result.(map[string]any)["steps"].([]map[string]any)
	if len(steps) != 2 || steps[0]["software"] != "nodejs" || steps[1]["software"] != "pm2" {
		t.Fatalf("dependency order = %#v", steps)
	}
	result, err = runner.Run(context.Background(), Request{HostID: "host-a", Tool: tool, Arguments: map[string]any{"software": []any{map[string]any{"software": "nodejs", "version": "22"}, map[string]any{"software": "git", "version": "2.51"}}}})
	if err != nil {
		t.Fatalf("per software versions plan: %v", err)
	}
	steps = result.(map[string]any)["steps"].([]map[string]any)
	if len(steps) != 2 || steps[0]["version"] != "22" || steps[1]["version"] != "2.51" {
		t.Fatalf("per software versions = %#v", steps)
	}
	if _, err := runner.Run(context.Background(), Request{HostID: "host-a", Tool: tool, Arguments: map[string]any{"software": []any{}}}); !errors.Is(err, ErrInvalidArguments) {
		t.Fatalf("empty plan error = %v, want ErrInvalidArguments", err)
	}
}

func TestPlanGuardRefusesAHostLimitedAfterPlanning(t *testing.T) {
	var calls int
	runner := MutationFunc(func(_ context.Context, request Request) (any, error) {
		calls++
		return map[string]any{"verified": true}, nil
	})
	registry := NewRegistry(nil)
	if err := registry.Register(NewMutatingConnector(runner)); err != nil {
		t.Fatal(err)
	}
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-a", Enabled: true}), nil)
	gateway := NewGateway(registry, resolver, &testAudit{})
	limited := errors.New("read-only")
	blocked := false
	gateway.PlanGuard = func(_ context.Context, hostID string) error {
		if blocked && hostID == "host-a" {
			return limited
		}
		return nil
	}
	admin := User{ID: "admin", Role: "admin"}
	plan, err := gateway.Plan(context.Background(), admin, "host-a", "service.restart", map[string]any{"service": "nginx"})
	if err != nil {
		t.Fatal(err)
	}
	blocked = true
	if _, err := gateway.Confirm(context.Background(), admin, plan.Token); !errors.Is(err, limited) || calls != 0 {
		t.Fatalf("guard must stop the plan: err=%v calls=%d", err, calls)
	}
	blocked = false
	if _, err := gateway.Confirm(context.Background(), admin, plan.Token); err != nil || calls != 1 {
		t.Fatalf("plan runs once the host is allowed again: err=%v calls=%d", err, calls)
	}
}
