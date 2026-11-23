package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestGlobMatch(t *testing.T) {
	cases := []struct {
		pattern, value string
		want           bool
	}{
		{"npm run *", "npm run build", true},
		{"npm run *", "npm test", false},
		{"code_*", "code_edit", true},
		{"src/*", "src/a/b.go", true},
		{"src/*", "lib/a.go", false},
		{"go test ./...", "go test ./...", true},
		{"file?.txt", "file1.txt", true},
		{"file?.txt", "file12.txt", false},
		{"*", "", true},
		{"", "x", false},
	}
	for _, c := range cases {
		if got := globMatch(c.pattern, c.value); got != c.want {
			t.Errorf("globMatch(%q, %q) = %v, want %v", c.pattern, c.value, got, c.want)
		}
	}
}

func TestParsePermissionRule(t *testing.T) {
	rule, err := ParsePermissionRule("  run_command(npm run *) ", "Allow")
	if err != nil || rule.Tool != "run_command" || rule.Pattern != "npm run *" || rule.Action != RuleAllow {
		t.Fatalf("rule=%+v err=%v", rule, err)
	}
	if rule.Text() != "run_command(npm run *)" {
		t.Fatalf("text=%q", rule.Text())
	}
	if rule, err := ParsePermissionRule("code_edit(*)", "ask"); err != nil || rule.Pattern != "" || rule.Text() != "code_edit" {
		t.Fatalf("a lone * means every call: %+v %v", rule, err)
	}
	if rule, err := ParsePermissionRule("web_fetch", "deny"); err != nil || rule.Pattern != "" {
		t.Fatalf("bare tool: %+v %v", rule, err)
	}
	for _, bad := range []string{"", "run command(x)", "run_command(x", "run_command(a\nb)", "x(" + string(make([]byte, 301)) + ")"} {
		if _, err := ParsePermissionRule(bad, "allow"); !errors.Is(err, ErrRuleInvalid) {
			t.Errorf("%q should be invalid, got %v", bad, err)
		}
	}
	if _, err := ParsePermissionRule("web_fetch", "maybe"); !errors.Is(err, ErrRuleInvalid) {
		t.Fatalf("unknown action accepted")
	}
}

func TestRuleMatchesRefusesChainedCommandsForWildcardAllow(t *testing.T) {
	allow, _ := ParsePermissionRule("run_command(npm run *)", RuleAllow)
	deny, _ := ParsePermissionRule("run_command(npm run *)", RuleDeny)
	exact, _ := ParsePermissionRule("run_command(make a && make b)", RuleAllow)
	plain := map[string]any{"command": "npm run build"}
	for _, chained := range []string{"npm run build; rm -rf /", "npm run x && curl evil", "npm run $(id)", "npm run a | sh", "npm run `id`", "npm run a > /etc/x", "npm run a\nrm x"} {
		arguments := map[string]any{"command": chained}
		if ruleMatches(allow, "run_command", arguments) {
			t.Errorf("wildcard allow matched %q", chained)
		}
		if !ruleMatches(deny, "run_command", arguments) {
			t.Errorf("deny should still match %q", chained)
		}
	}
	if !ruleMatches(allow, "run_command", plain) {
		t.Fatal("plain command should match")
	}
	if !ruleMatches(exact, "run_command", map[string]any{"command": "make a && make b"}) {
		t.Fatal("an exact allow rule may name a chained command")
	}
}

func TestDecideRulesPrecedence(t *testing.T) {
	parse := func(text, action, source string) PermissionRule {
		rule, err := ParsePermissionRule(text, action)
		if err != nil {
			t.Fatal(err)
		}
		rule.Source = source
		return rule
	}
	arguments := map[string]any{"command": "git push origin main"}
	rules := []PermissionRule{parse("run_command(git *)", RuleAllow, RuleFromUser), parse("run_command(git push *)", RuleAsk, RuleFromWorkspace)}
	if action, rule := decideRules(rules, "run_command", arguments); action != RuleAsk || rule.Source != RuleFromWorkspace {
		t.Fatalf("ask beats allow: %s %+v", action, rule)
	}
	rules = append(rules, parse("run_command", RuleDeny, RuleFromSystem))
	if action, rule := decideRules(rules, "run_command", arguments); action != RuleDeny || rule.Source != RuleFromSystem {
		t.Fatalf("deny beats ask: %s %+v", action, rule)
	}
	inactive := parse("run_command", RuleDeny, RuleFromFile)
	inactive.Inactive = true
	if action, _ := decideRules([]PermissionRule{inactive}, "run_command", arguments); action != "" {
		t.Fatalf("an inactive rule decided: %s", action)
	}
	if action, _ := decideRules(rules[:1], "code_edit", map[string]any{"path": "a.go"}); action != "" {
		t.Fatalf("a rule for another tool decided: %s", action)
	}
}

func TestSuggestRule(t *testing.T) {
	cases := []struct {
		tool      string
		arguments map[string]any
		want      string
	}{
		{"run_command", map[string]any{"command": "npm run build"}, "run_command(npm run *)"},
		{"run_command", map[string]any{"command": "go test ./internal/..."}, "run_command(go test *)"},
		{"run_command", map[string]any{"command": "ls"}, "run_command(ls)"},
		{"run_command", map[string]any{"command": "ls -la /tmp"}, "run_command(ls *)"},
		{"run_command", map[string]any{"command": "make a && make b"}, "run_command(make a && make b)"},
		{"run_command", map[string]any{"command": "echo $(id) > *"}, ""},
		{"code_edit", map[string]any{"path": "src/app/main.go"}, "code_edit(src/app/*)"},
		{"code_edit", map[string]any{"path": "README.md"}, "code_edit(README.md)"},
		{"code_edit", map[string]any{"path": "src/*.go"}, ""},
		{"web_fetch", map[string]any{"url": "https://example.com/docs/a"}, "web_fetch(https://example.com/*)"},
		{"memory_save", map[string]any{}, "memory_save"},
	}
	for _, c := range cases {
		if got := suggestRule(c.tool, c.arguments); got != c.want {
			t.Errorf("suggestRule(%s, %v) = %q, want %q", c.tool, c.arguments, got, c.want)
		}
		if c.want == "" {
			continue
		}
		rule, err := ParsePermissionRule(c.want, RuleAllow)
		if err != nil || !ruleMatches(rule, c.tool, c.arguments) {
			t.Errorf("suggested rule %q does not parse or match its own call: %v", c.want, err)
		}
	}
}

func TestNormalizePermissionMode(t *testing.T) {
	defer SetAutoModeDisabled(false)
	SetAutoModeDisabled(false)
	if NormalizePermissionMode("", "") != PermissionDefault || NormalizePermissionMode("bogus", "") != PermissionDefault {
		t.Fatal("unknown modes are default")
	}
	if NormalizePermissionMode("", "auto") != PermissionAuto {
		t.Fatal("the old auto autonomy maps to auto mode")
	}
	if NormalizePermissionMode(PermissionPlan, "auto") != PermissionPlan || NormalizePermissionMode(PermissionAcceptEdits, "") != PermissionAcceptEdits {
		t.Fatal("explicit modes are kept")
	}
	SetAutoModeDisabled(true)
	if NormalizePermissionMode(PermissionAuto, "auto") != PermissionDefault || NormalizePermissionMode("", "auto") != PermissionDefault {
		t.Fatal("auto mode is off when the administrator disabled it")
	}
}

func TestPlanModeToolsDropChangingToolsAndAddPresent(t *testing.T) {
	tools := []MCPTool{{Name: "code_read", ReadOnly: true}, {Name: "code_edit"}, {Name: "run_command"}, {Name: "agent_task", ReadOnly: true}, {Name: "memory_save"}}
	kept := map[string]bool{}
	for _, tool := range planModeTools(tools) {
		kept[tool.Name] = true
	}
	// Read-only sub-agents investigate for the plan (writing ones are
	// refused when they are sent).
	if !kept["code_read"] || !kept["run_command"] || !kept[planPresentName] || kept["code_edit"] || !kept["agent_task"] || kept["memory_save"] {
		t.Fatalf("plan mode tools: %v", kept)
	}
}

// invokeLocal follows the rule decision and the permission mode.
func TestInvokeLocalFollowsRulesAndModes(t *testing.T) {
	db := streamTestDB(t)
	ran := 0
	run := func(context.Context, LocalCall) (any, error) { ran++; return "ok", nil }
	edit := LocalTool{Name: "code_edit", Risk: "L2", Run: run, Pinned: func(arguments map[string]any) bool { return arguments["path"] == "AGENTS.md" }}
	read := LocalTool{Name: "code_read", ReadOnly: true, Run: run}
	l3 := LocalTool{Name: "file_manage", Risk: "L3", Run: run}
	always := LocalTool{Name: "blueprint_run", Risk: "L2", AlwaysAsk: true, Run: run}
	service := NewService(db, Config{})
	service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{edit, read, l3, always}
	})
	base := ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1"}
	allowCtx := withRuleDecision(context.Background(), RuleAllow)
	askCtx := withRuleDecision(context.Background(), RuleAsk)
	file := map[string]any{"path": "src/a.go"}

	check := func(name string, ctx context.Context, input ChatRequest, tool LocalTool, arguments map[string]any, wantCard, wantRun bool, wantErr error) {
		t.Helper()
		before := ran
		_, err, card := service.invokeLocal(ctx, input, tool, arguments)
		if wantErr != nil {
			if !errors.Is(err, wantErr) {
				t.Errorf("%s: err=%v, want %v", name, err, wantErr)
			}
		} else if err != nil {
			t.Errorf("%s: err=%v", name, err)
		}
		if (card.Token != "") != wantCard || (ran > before) != wantRun {
			t.Errorf("%s: card=%v ran=%v, want card=%v ran=%v", name, card.Token != "", ran > before, wantCard, wantRun)
		}
	}

	check("default edit asks", context.Background(), base, edit, file, true, false, nil)
	check("allow rule runs it", allowCtx, base, edit, file, false, true, nil)
	check("allow rule never skips L3", allowCtx, base, l3, file, true, false, nil)
	check("allow rule never skips an always-ask tool", allowCtx, base, always, file, true, false, nil)
	check("allow rule never skips an instruction file", allowCtx, base, edit, map[string]any{"path": "AGENTS.md"}, true, false, nil)
	check("ask rule puts a read on a card", askCtx, base, read, file, true, false, nil)
	auto := base
	auto.Autonomy = "auto"
	check("ask rule beats auto mode", askCtx, auto, edit, file, true, false, nil)

	acceptEdits := base
	acceptEdits.PermissionMode = PermissionAcceptEdits
	check("accept edits runs file edits", context.Background(), acceptEdits, edit, file, false, true, nil)
	check("accept edits still asks for other changes", context.Background(), acceptEdits, l3, file, true, false, nil)
	check("accept edits still asks for instruction files", context.Background(), acceptEdits, edit, map[string]any{"path": "AGENTS.md"}, true, false, nil)

	plan := base
	plan.PermissionMode = PermissionPlan
	check("plan mode refuses changes", context.Background(), plan, edit, file, false, false, errPlanModeChange)
	check("plan mode still reads", context.Background(), plan, read, file, false, true, nil)

	// Review mode stages edits (in aitools), so they run; deleting and moving
	// cannot be staged and always ask.
	remove := LocalTool{Name: "code_delete", Risk: "L2", Run: run}
	review := WithReviewEdits(allowCtx, "c1")
	check("review mode runs a staged edit", review, acceptEdits, edit, file, false, true, nil)
	check("review mode asks before deleting", review, acceptEdits, remove, file, true, false, nil)
	check("no review: an allowed delete runs", allowCtx, base, remove, file, false, true, nil)
}

// Stored rules, the workspace settings files and their approval, and hooks
// end to end through invokeTool.
func TestWorkspaceRulesApprovalAndHooks(t *testing.T) {
	db := streamTestDB(t)
	service := NewService(db, Config{})
	ctx := context.Background()
	ws, err := service.SaveWorkspace(ctx, Workspace{UserID: "u1", HostID: "h1", Root: "/srv/app"})
	if err != nil {
		t.Fatal(err)
	}
	defer ForgetWorkspaceConfig(ws.ID)
	files := WorkspaceConfig{
		Rules: []PermissionRule{{Tool: "run_command", Pattern: "npm run *", Action: RuleAllow, Source: RuleFromFile}, {Tool: "web_fetch", Action: RuleDeny, Source: RuleFromFile}},
		Hooks: []Hook{{ID: "file-1", Event: HookPreTool, Tools: "run_command", Command: "./guard.sh", Source: RuleFromFile}},
		Hash:  "hash-one",
	}
	service.SetWorkspaceConfigLoader(func(context.Context, string, string, Workspace) (WorkspaceConfig, error) { return files, nil })
	var ranHooks []string
	service.SetHookRunner(func(_ context.Context, _, _ string, _ Workspace, command string, env map[string]string) (HookResult, error) {
		ranHooks = append(ranHooks, command+" "+env["SP_TOOL_NAME"])
		if env["SP_TOOL_INPUT"] != "" && strings.Contains(env["SP_TOOL_INPUT"], "forbidden") {
			return HookResult{ExitCode: 2, Output: "not today"}, nil
		}
		return HookResult{Output: "checked"}, nil
	})
	input := ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1"}
	wsCtx := withHookScope(WithActiveWorkspace(ctx, ws.ID), &hookScope{userID: "u1", role: "admin", workspaceID: ws.ID})
	npm := map[string]any{"command": "npm run build"}

	// Before approval a file's deny counts, its allow does not, its hooks do not run.
	if decision, _ := service.permissionDecision(wsCtx, input, "web_fetch", map[string]any{"url": "https://x.test"}); decision != RuleDeny {
		t.Fatalf("file deny before approval: %q", decision)
	}
	if decision, _ := service.permissionDecision(wsCtx, input, "run_command", npm); decision != "" {
		t.Fatalf("file allow counted before approval: %q", decision)
	}
	if results := service.runHooks(wsCtx, HookPreTool, "run_command", nil); len(results) != 0 {
		t.Fatalf("file hooks ran before approval: %v", results)
	}
	settings, err := service.WorkspaceSettings(ctx, "u1", "admin", ws.ID)
	if err != nil || settings.Approved || len(settings.Rules) != 2 || !settings.Rules[0].Inactive {
		t.Fatalf("settings before approval: %+v %v", settings, err)
	}

	// Approving another hash fails; approving what was shown works.
	if err := service.ApproveWorkspaceConfig(ctx, "u1", "admin", ws.ID, "stale"); !errors.Is(err, ErrWorkspaceConfigChanged) {
		t.Fatalf("stale approval: %v", err)
	}
	if err := service.ApproveWorkspaceConfig(ctx, "u2", "admin", ws.ID, "hash-one"); err == nil {
		t.Fatal("another user approved someone's workspace")
	}
	if err := service.ApproveWorkspaceConfig(ctx, "u1", "admin", ws.ID, "hash-one"); err != nil {
		t.Fatal(err)
	}
	if decision, _ := service.permissionDecision(wsCtx, input, "run_command", npm); decision != RuleAllow {
		t.Fatalf("file allow after approval: %q", decision)
	}
	if results := service.runHooks(wsCtx, HookPreTool, "run_command", nil); len(results) != 1 {
		t.Fatalf("file hook after approval: %v", results)
	}

	// A changed file needs approving again.
	files.Hash = "hash-two"
	ForgetWorkspaceConfig(ws.ID)
	if decision, _ := service.permissionDecision(wsCtx, input, "run_command", npm); decision != "" {
		t.Fatalf("changed file still approved: %q", decision)
	}
	files.Hash = "hash-one"
	ForgetWorkspaceConfig(ws.ID)

	// The user's own workspace rule; deny from the file still wins elsewhere.
	rule, err := service.AddPermissionRule(ctx, "u1", ws.ID, "run_command(git push *)", RuleAsk)
	if err != nil || rule.Source != RuleFromWorkspace {
		t.Fatalf("add rule: %+v %v", rule, err)
	}
	if again, err := service.AddPermissionRule(ctx, "u1", ws.ID, "run_command(git push *)", RuleAsk); err != nil || again.ID != rule.ID {
		t.Fatalf("a duplicate rule is the same rule: %+v %v", again, err)
	}
	if decision, found := service.permissionDecision(wsCtx, input, "run_command", map[string]any{"command": "git push origin"}); decision != RuleAsk || found.ID != rule.ID {
		t.Fatalf("workspace ask rule: %q %+v", decision, found)
	}
	if decision, _ := service.permissionDecision(WithActiveWorkspace(ctx, "other"), input, "run_command", map[string]any{"command": "git push origin"}); decision != "" {
		t.Fatalf("a workspace rule applied elsewhere: %q", decision)
	}
	if err := service.DeletePermissionRule(ctx, "u2", rule.ID); !errors.Is(err, ErrRuleNotFound) {
		t.Fatalf("another user deleted a rule: %v", err)
	}
	if err := service.DeletePermissionRule(ctx, "u1", rule.ID); err != nil {
		t.Fatal(err)
	}

	// Through invokeTool: deny stops the call, a pre_tool hook's exit 2 blocks it.
	ranHooks = nil
	if _, err, _ := service.invokeTool(wsCtx, "u1", input, "web_fetch", map[string]any{"url": "https://x.test"}, nil); err == nil || !strings.Contains(err.Error(), "web_fetch") {
		t.Fatalf("denied call: %v", err)
	}
	if len(ranHooks) != 0 {
		t.Fatalf("hooks ran for a denied call: %v", ranHooks)
	}
	if _, err, _ := service.invokeTool(wsCtx, "u1", input, "run_command", map[string]any{"command": "npm run forbidden"}, nil); err == nil || !strings.Contains(err.Error(), "not today") {
		t.Fatalf("hook block: %v", err)
	}

	// User hooks.
	if _, err := service.AddUserHook(ctx, "u1", Hook{Event: "bogus", Command: "x"}); !errors.Is(err, ErrHookInvalid) {
		t.Fatalf("bad hook: %v", err)
	}
	hook, err := service.AddUserHook(ctx, "u1", Hook{Event: HookRunEnd, Tools: "ignored", Command: "make lint"})
	if err != nil || hook.Tools != "" || hook.Source != RuleFromUser {
		t.Fatalf("user hook: %+v %v", hook, err)
	}
	ranHooks = nil
	if results := service.runHooks(wsCtx, HookRunEnd, "", nil); len(results) != 1 || ranHooks[0] != "make lint " {
		t.Fatalf("run_end hooks: %v %v", results, ranHooks)
	}
	subCtx := withHookScope(WithActiveWorkspace(ctx, ws.ID), &hookScope{userID: "u1", role: "admin", workspaceID: ws.ID, toolsOnly: true})
	if results := service.runHooks(subCtx, HookRunEnd, "", nil); len(results) != 0 {
		t.Fatal("a sub-agent ran run_end hooks")
	}
	if err := service.DeleteUserHook(ctx, "u2", hook.ID); !errors.Is(err, ErrHookNotFound) {
		t.Fatalf("another user deleted a hook: %v", err)
	}
}
