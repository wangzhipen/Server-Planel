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

func TestDelegatedToolScope(t *testing.T) {
	s, _ := newTestService(t)
	ctx := WithActiveWorkspace(context.Background(), "current")
	run := func(ctx context.Context, call LocalCall) (any, error) { return true, nil }
	child := ChatRequest{Headless: true, HostID: "one", SubAgent: &SubAgentRun{}}
	host := ChatRequest{Headless: true, HostID: "one", ContextType: "ai-fanout"}
	parent := ChatRequest{HostID: "one"}
	for _, tc := range []struct {
		input ChatRequest
		name  string
		args  map[string]any
		want  bool
	}{
		{child, "code_read", map[string]any{"workspaceId": "current"}, true},
		{child, "code_read", map[string]any{"workspaceId": "other"}, false},
		{child, "host_metrics", map[string]any{"hostId": "two"}, false},
		{child, "host_metrics", map[string]any{"hostIds": []any{"one", "two"}}, false},
		{host, "host_metrics", map[string]any{"hostId": "one"}, true},
		{host, "host_metrics", map[string]any{"hostId": "two"}, false},
		{host, "panel_api_read", map[string]any{"pathParams": map[string]any{"hostId": "two"}}, false},
		{child, "panel_api_read", map[string]any{"query": map[string]any{"hostId": "two"}}, false},
		{child, "panel_api_read", map[string]any{"body": map[string]any{"workspaceId": "other"}}, false},
		{host, "code_read", map[string]any{"workspaceId": "current"}, false},
		{child, "list_alerts", nil, true},
		{child, "list_hosts", nil, false},
		{child, "ws_list", nil, false},
		{child, "panel_world_model", nil, false},
		{host, "panel_overview", nil, false},
		{host, "panel_workflow_manage", nil, false},
		{parent, "panel_overview", nil, true},
		{parent, "host_metrics", map[string]any{"hostId": "two"}, true},
		{parent, agentToolName, map[string]any{"hostId": "two"}, false},
		{parent, agentToolName, map[string]any{"workspaceId": "other"}, false},
		{parent, fanoutToolName, map[string]any{"hostIds": []any{"one", "two"}}, true},
	} {
		local := LocalTool{Name: tc.name, ReadOnly: true, Run: run}
		val, err, _ := s.invokeTool(ctx, "u", tc.input, tc.name, tc.args, []MCPTool{{Name: tc.name, ReadOnly: true, local: &local}})
		if (val == true && err == nil) != tc.want {
			t.Errorf("%s %+v: result=%v, err=%v, want allowed=%t", tc.name, tc.args, val, err, tc.want)
		}
	}
}

func TestParseAgentDef(t *testing.T) {
	def, ok := ParseAgentDef(".server-panel/agents/DB-Expert.md", "---\r\nname: db-expert\r\ndescription: \"Knows the schema\"\r\ntools: [code_read, code_grep, run_command]\r\nmodel: light\r\n---\r\nYou know the database.\r\n", "workspace")
	if !ok || def.Name != "db-expert" || def.Description != "Knows the schema" || def.Model != "light" || len(def.Tools) != 3 || !def.Writes || def.Prompt != "You know the database." {
		t.Fatalf("parsed %+v %v", def, ok)
	}
	reader, ok := ParseAgentDef("finder.md", "---\ntools: code_read, code_grep\n---\nFind things.\nMore.", "user")
	if !ok || reader.Name != "finder" || reader.Writes || reader.Description != "Find things." || reader.Source != "user" {
		t.Fatalf("reader %+v %v", reader, ok)
	}
	plain, ok := ParseAgentDef("plain.md", "No front matter here.", "workspace")
	if !ok || plain.Name != "plain" || len(plain.Tools) != 0 || plain.Writes {
		t.Fatalf("plain %+v %v", plain, ok)
	}
	for name, text := range map[string]string{"Bad Name.md": "x", "empty.md": "---\nname: empty\n---\n", "explore.md": "Shadow the built-in.", "long.md": "---\nmodel: " + strings.Repeat("m", 200) + "\n---\nx"} {
		if _, ok := ParseAgentDef(name, text, "workspace"); ok {
			t.Fatalf("%s should be refused", name)
		}
	}
	files := []AgentFile{{Path: "a.md", Text: "user's a", Source: "user"}, {Path: "a.md", Text: "workspace a", Source: "workspace"}, {Path: "b.md", Text: "b", Source: "user"}}
	defs := customAgents(files)
	if len(defs) != 2 || defs[0].Name != "a" || defs[0].Prompt != "workspace a" {
		t.Fatalf("workspace agent should win: %+v", defs)
	}
	if section := agentsPrompt(append(append([]AgentDef{}, builtinAgents...), defs...)); !strings.Contains(section, "- a：workspace a") || strings.Contains(section, "explore") {
		t.Fatalf("agents prompt %q", section)
	}
}

func TestSubAgentTools(t *testing.T) {
	local := func(name string, readOnly, conditional bool) MCPTool {
		tool := LocalTool{Name: name, ReadOnly: readOnly}
		if conditional {
			tool.NeedsConfirm = func(map[string]any) bool { return true }
		}
		return MCPTool{Name: name, ReadOnly: readOnly, local: &tool}
	}
	all := []MCPTool{local("code_read", true, false), local("code_edit", false, false), local("host_exec", false, true), local("agent_task", true, false), local("ws_deploy", false, false), local("term_open", false, false), {Name: "mcp_write"}, {Name: "mcp_read", ReadOnly: true}}
	names := func(tools []MCPTool) string {
		out := []string{}
		for _, tool := range tools {
			out = append(out, tool.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names(subAgentTools(all, &SubAgentRun{Agent: "explore"})); got != "code_read,host_exec,mcp_read" {
		t.Fatalf("explore tools %s", got)
	}
	if got := names(subAgentTools(all, &SubAgentRun{Agent: "general", Writes: true})); got != "code_read,code_edit,host_exec,mcp_read" {
		t.Fatalf("general tools %s", got)
	}
	if got := names(subAgentTools(all, &SubAgentRun{Agent: "custom", Writes: true, Tools: map[string]bool{"code_edit": true, "agent_task": true}})); got != "code_edit" {
		t.Fatalf("custom tools %s", got)
	}
	if prompt := subAgentPrompt(&SubAgentRun{Agent: "review", Prompt: "Check it."}); !strings.Contains(prompt, "子 Agent（review）") || !strings.Contains(prompt, "Check it.") {
		t.Fatalf("prompt %q", prompt)
	}
}

func TestAgentTasks(t *testing.T) {
	s := &Service{}
	ctx := withRunConversation(WithRequestID(context.Background(), "run-1"), "conv-1")
	var running, peak, writers, writePeak atomic.Int32
	var mu sync.Mutex
	seen := map[string]ChatRequest{}
	release := make(chan struct{})
	runner := func(ctx context.Context, userID string, request ChatRequest, observe func(streamEvent)) (string, []string, error) {
		now := running.Add(1)
		defer running.Add(-1)
		for {
			old := peak.Load()
			if now <= old || peak.CompareAndSwap(old, now) {
				break
			}
		}
		if request.SubAgent.Writes {
			w := writers.Add(1)
			defer writers.Add(-1)
			if w > writePeak.Load() {
				writePeak.Store(w)
			}
		}
		if ChangeRunID(ctx) != "run-1" || !strings.HasPrefix(requestID(ctx), "run-1/agent-") {
			t.Errorf("sub-agent ids %q %q", ChangeRunID(ctx), requestID(ctx))
		}
		mu.Lock()
		seen[request.Messages[0].Content] = request
		mu.Unlock()
		observe(streamEvent{Type: "tool.started", ToolName: "code_read"})
		switch request.Messages[0].Content {
		case "slow":
			select {
			case <-release:
			case <-ctx.Done():
				return "", nil, ctx.Err()
			}
		case "budget":
			return "partial", nil, ErrRunBudget
		case "broken":
			return "", nil, errors.New("provider down")
		}
		time.Sleep(20 * time.Millisecond)
		return "found it in main.go:12", []string{"code_read"}, nil
	}
	tasks := []any{
		map[string]any{"agent": "explore", "task": "a"},
		map[string]any{"agent": "general", "task": "b"},
		map[string]any{"agent": "general", "task": "c"},
		map[string]any{"task": "budget"},
		map[string]any{"agent": "review", "task": "broken", "title": "Review"},
	}
	out, err := s.runAgentTasks(ctx, LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"tasks": tasks, "concurrency": float64(2)}}, runner)
	if err != nil {
		t.Fatal(err)
	}
	result := out.(map[string]any)
	rows := result["agents"].([]AgentResult)
	statuses := []string{}
	for _, row := range rows {
		statuses = append(statuses, row.Status)
	}
	if strings.Join(statuses, ",") != "done,done,done,over_budget,failed" || rows[4].Title != "Review" || rows[0].Answer != "found it in main.go:12" || rows[3].Agent != "explore" {
		t.Fatalf("rows %+v", rows)
	}
	if peak.Load() > 2 || writePeak.Load() > 1 {
		t.Fatalf("ran %d at once, %d writers at once", peak.Load(), writePeak.Load())
	}
	if request := seen["b"]; request.ContextType != agentContextType || !request.Headless || request.SubAgent == nil || !request.SubAgent.Writes || request.SubAgent.ConversationID != "conv-1" || request.Memory == nil || *request.Memory {
		t.Fatalf("general request %+v", request)
	}
	views := s.SubAgents("u1", "conv-1")
	if len(views) != 5 || views[0].Tools != 1 || views[0].FinishedAt == nil || views[0].RunID != "run-1" {
		t.Fatalf("views %+v", views)
	}
	if len(s.SubAgents("u2", "conv-1")) != 0 {
		t.Fatal("another user sees the agents")
	}

	// Stopping one leaves the rest of the run alone.
	done := make(chan map[string]any)
	go func() {
		out, _ := s.runAgentTasks(ctx, LocalCall{UserID: "u1", Arguments: map[string]any{"tasks": []any{map[string]any{"task": "slow"}}}}, runner)
		done <- out.(map[string]any)
	}()
	var slow SubAgentView
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		for _, view := range s.SubAgents("u1", "conv-1") {
			if view.Status == "running" {
				slow = view
			}
		}
		if slow.ID != "" {
			break
		}
	}
	if slow.ID == "" {
		t.Fatal("the slow agent never ran")
	}
	if err := s.StopSubAgent("u2", "conv-1", slow.ID); !errors.Is(err, ErrSubAgentMissing) {
		t.Fatalf("another user stopped it: %v", err)
	}
	if err := s.StopSubAgent("u1", "conv-1", slow.ID); err != nil {
		t.Fatal(err)
	}
	stopped := (<-done)["agents"].([]AgentResult)[0]
	if stopped.Status != "stopped" || stopped.Error != "用户停止了这个子 Agent" {
		t.Fatalf("stopped %+v", stopped)
	}
	if err := s.StopSubAgent("u1", "conv-1", slow.ID); !errors.Is(err, ErrSubAgentMissing) {
		t.Fatalf("stopping a finished agent: %v", err)
	}
	close(release)

	for _, bad := range []map[string]any{{}, {"tasks": []any{map[string]any{"task": ""}}}, {"tasks": []any{map[string]any{"agent": "nobody", "task": "x"}}}, {"tasks": make([]any, agentMaxTasks+1)}} {
		if _, err := s.runAgentTasks(ctx, LocalCall{UserID: "u1", Arguments: bad}, runner); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	// Plan mode sends read-only agents only (found in acceptance, r422).
	planning := withPlanMode(ctx)
	if _, err := s.runAgentTasks(planning, LocalCall{UserID: "u1", Arguments: map[string]any{"tasks": []any{map[string]any{"agent": "general", "task": "b"}}}}, runner); !errors.Is(err, errPlanModeAgent) {
		t.Fatalf("a writing agent while planning: %v", err)
	}
	if out, err := s.runAgentTasks(planning, LocalCall{UserID: "u1", Arguments: map[string]any{"tasks": []any{map[string]any{"agent": "explore", "task": "a"}}}}, runner); err != nil || out.(map[string]any)["agents"].([]AgentResult)[0].Status != "done" {
		t.Fatalf("a read-only agent while planning: %v %v", out, err)
	}
	if tasks, err := parseAgentTasks(map[string]any{"task": "one task", "agent": "Review"}); err != nil || len(tasks) != 1 || tasks[0].Agent != "review" || tasks[0].Title != "one task" {
		t.Fatalf("single task %+v %v", tasks, err)
	}
}

func TestAgentBudgetAndRunLimit(t *testing.T) {
	if agentBudget(nil, 3).tokens != agentDefaultBudget {
		t.Fatal("default budget")
	}
	parent := &usageMeter{tokenCap: 100000, total: 40000, reported: true}
	if got := agentBudget(parent, 2).tokens; got != 30000 {
		t.Fatalf("shared budget %d", got)
	}
	if got := agentBudget(&usageMeter{tokenCap: 10000, total: 9000, reported: true}, 4).tokens; got != 250 {
		t.Fatalf("share exceeded the parent cap: %d", got)
	}
	defer SetMaxRuns(0)
	if MaxRuns() != 3 {
		t.Fatalf("default runs %d", MaxRuns())
	}
	SetMaxRuns(6)
	if MaxRuns() != 6 {
		t.Fatal("set runs")
	}
	SetMaxRuns(9)
	if MaxRuns() != 3 {
		t.Fatal("out of range falls back")
	}
	if !errors.Is(ErrRunLimit, ErrRunBusy) {
		t.Fatal("ErrRunLimit is a busy error")
	}
}

// Acceptance 2026-11-23 (bug 26): an agent that only lists reading tools
// (code_glob among them) reads; it gets no worktree and is not shown as one
// that changes files.
func TestReadOnlyCustomAgent(t *testing.T) {
	def, ok := ParseAgentDef("line-counter.md", "---\nname: line-counter\ndescription: counts lines\ntools: code_read, code_glob, code_grep, git_show, lsp_symbols\n---\nCount lines.", "workspace")
	if !ok || def.Writes {
		t.Fatalf("read-only agent parsed as %+v (ok=%v)", def, ok)
	}
	def, ok = ParseAgentDef("fixer.md", "---\nname: fixer\ndescription: fixes\ntools: code_read, code_edit\n---\nFix it.", "workspace")
	if !ok || !def.Writes {
		t.Fatalf("an agent with code_edit must write: %+v", def)
	}
}
