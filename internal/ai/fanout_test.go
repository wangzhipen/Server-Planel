package ai

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFanoutRunsEachHostApartAndSkipsHostsWithAIOff(t *testing.T) {
	service := NewService(streamTestDB(t), Config{})
	if _, err := service.SetHostPolicies(context.Background(), map[string]string{"h-off": HostAIOff}); err != nil {
		t.Fatal(err)
	}
	var running, peak int32
	var mu sync.Mutex
	prompts := map[string]string{}
	ids := map[string]int{}
	ctx, parent := withUsageMeter(withModelChoice(WithRequestID(context.Background(), "req-parent"), "prov-chat", "model-chat"))
	run := func(ctx context.Context, request TaskRequest) (TaskResult, error) {
		now := atomic.AddInt32(&running, 1)
		for {
			old := atomic.LoadInt32(&peak)
			if now <= old || atomic.CompareAndSwapInt32(&peak, old, now) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		atomic.AddInt32(&running, -1)
		if meterFrom(ctx) == parent {
			t.Error("a sub-run must not share the parent's meter")
		}
		if workspaces, ok := RunWorkspacesOf(ctx); !ok || len(workspaces) != 0 || ActiveWorkspace(ctx) != "" || workspaceOpenRequired(ctx) {
			t.Errorf("host %s inherited parent project %q %+v", request.HostID, ActiveWorkspace(ctx), workspaces)
		}
		// The parent's retries are spent; each host still gets its own.
		own := withProviderRetryBudget(ctx)
		for try := 0; try < providerRetriesPerRound; try++ {
			if err := requireProviderRetry(own); err != nil {
				t.Errorf("sub-run retry %d: %v", try+1, err)
			}
		}
		if err := requireProviderRetry(own); !errors.Is(err, ErrProviderRetryBudget) {
			t.Errorf("a sub-run's own budget is still bounded: %v", err)
		}
		// Sub-runs use the conversation's provider and model; without them
		// they fell back to a default that may not exist.
		if request.ProviderID != "prov-chat" || request.Model != "model-chat" {
			t.Errorf("sub-run did not get the conversation's model: %q %q", request.ProviderID, request.Model)
		}
		if request.Autonomy != HeadlessReadOnly || request.ContextType != "ai-fanout" {
			t.Errorf("sub-run may change things: %+v", request)
		}
		mu.Lock()
		prompts[request.HostID] = request.Prompt
		ids[requestID(ctx)]++
		mu.Unlock()
		switch request.HostID {
		case "h2":
			// A proposal naming another host is pinned to its own host.
			return TaskResult{Content: "磁盘 92%\n```json\n{\"summary\":\"磁盘快满\",\"issues\":true,\"changes\":[{\"tool\":\"host_exec\",\"arguments\":{\"hostId\":\"h9\",\"command\":\"journalctl --vacuum-size=200M\"},\"why\":\"日志太大\"}]}\n```", Tokens: 900}, nil
		case "h3":
			return TaskResult{Tokens: 8000}, ErrRunBudget
		case "h4":
			return TaskResult{}, errors.New("provider down")
		}
		return TaskResult{Content: "```json\n{\"summary\":\"一切正常\",\"issues\":false,\"changes\":[]}\n```", Tokens: 500}, nil
	}
	parent.setCap(100000)
	ctx = withProviderRetryBudget(ctx)
	for try := 0; try < providerRetriesPerRound; try++ {
		_ = requireProviderRetry(ctx)
	}
	ctx = WithRunWorkspaces(WithActiveWorkspace(ctx, "parent"), []Workspace{{ID: "parent", HostID: "h1"}})
	ctx = context.WithValue(ctx, workspaceOpenRequiredKey{}, true)
	out, err := service.runFanout(ctx, LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"task": "看磁盘", "concurrency": float64(2), "hostIds": []any{"h1", "h2", "h3", "h4", "h-off", "h1", "h5"}}}, run)
	if err != nil {
		t.Fatal(err)
	}
	// Each sub-run has a request id of its own; a shared one made them all fail
	// as a duplicate request.
	for id, count := range ids {
		if count != 1 || id == "" || id == "req-parent" || !strings.HasPrefix(id, "req-parent/fanout-") {
			t.Fatalf("sub-run request ids: %v", ids)
		}
	}
	result := out.(map[string]any)
	rows := result["hosts"].([]FanoutResult)
	if len(rows) != 6 {
		t.Fatalf("duplicates must collapse: %d rows", len(rows))
	}
	if peak > 2 {
		t.Fatalf("concurrency cap ignored: %d at once", peak)
	}
	if _, reached := prompts["h-off"]; reached {
		t.Fatal("a host with AI access off was reached")
	}
	byHost := map[string]FanoutResult{}
	for _, row := range rows {
		byHost[row.HostID] = row
	}
	if byHost["h-off"].Status != "skipped" || byHost["h1"].Status != "ok" || byHost["h3"].Status != "over_budget" || byHost["h4"].Status != "failed" {
		t.Fatalf("statuses: %+v", byHost)
	}
	h2 := byHost["h2"]
	if h2.Status != "issues" || len(h2.Changes) != 1 || h2.Changes[0].Arguments["hostId"] != "h2" || h2.Summary != "磁盘快满" {
		t.Fatalf("proposal: %+v", h2)
	}
	if !strings.Contains(prompts["h1"], "h1") || !strings.Contains(prompts["h1"], "不做任何修改") {
		t.Fatalf("sub-task prompt: %s", prompts["h1"])
	}
	if result["tokenBudgetEach"].(int64) != 100000/6 {
		t.Fatalf("budget each: %v", result["tokenBudgetEach"])
	}
	if result["note"] == nil {
		t.Fatal("proposals need the note that they have not run")
	}
}

func TestFanoutBudgetAndLimits(t *testing.T) {
	if got := fanoutBudget(nil, 10).tokens; got != fanoutDefaultBudget {
		t.Fatalf("no parent cap: %d", got)
	}
	parent := &usageMeter{tokenCap: 100000, total: 20000, reported: true}
	if got := fanoutBudget(parent, 4).tokens; got != 20000 {
		t.Fatalf("split of what is left: %d", got)
	}
	if got := fanoutBudget(&usageMeter{tokenCap: 10000}, 20).tokens; got != 500 {
		t.Fatalf("share exceeded the parent cap: %d", got)
	}
	service := NewService(streamTestDB(t), Config{})
	never := func(context.Context, TaskRequest) (TaskResult, error) {
		t.Fatal("must not run")
		return TaskResult{}, nil
	}
	many := []any{}
	for index := 0; index <= fanoutMaxTargets; index++ {
		many = append(many, "h"+strings.Repeat("x", index))
	}
	for name, arguments := range map[string]map[string]any{
		"no task":  {"hostIds": []any{"h1"}},
		"no hosts": {"task": "看看"},
		"too many": {"task": "看看", "hostIds": many},
	} {
		if _, err := service.runFanout(context.Background(), LocalCall{UserID: "u1", Role: "admin", Arguments: arguments}, never); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

// A sub-run never gets task_fanout again, and the tool itself is read-only.
func TestFanoutIsNotOfferedInsideASubRun(t *testing.T) {
	service := NewService(streamTestDB(t), Config{})
	service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "host_metrics", ReadOnly: true}}
	})
	has := func(contextType string) bool {
		for _, tool := range service.toolset(context.Background(), "u1", "admin", "", contextType) {
			if tool.Name == fanoutToolName {
				if !tool.ReadOnly {
					t.Fatal("task_fanout must be read-only")
				}
				return true
			}
		}
		return false
	}
	if !has("ai") {
		t.Fatal("task_fanout missing from chat")
	}
	if has("ai-fanout") {
		t.Fatal("a sub-run can fan out again")
	}
}
