package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestPlanRetainsWorkspaceUntilApproval(t *testing.T) {
	ctx := WithActiveWorkspace(context.Background(), "ws-1")
	s := NewService(streamTestDB(t), Config{})
	var got []string
	capture := func(ctx context.Context, call LocalCall) (any, error) {
		if ActiveWorkspace(ctx) != stringArgument(call.Arguments, "workspaceId") {
			t.Error("step context and approved workspace differ")
		}
		got = append(got, stringArgument(call.Arguments, "workspaceId"))
		return "ok", nil
	}
	params := map[string]any{"properties": map[string]any{"workspaceId": map[string]any{}}}
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "code_write", Parameters: params, Run: capture}, {Name: "run_test", Parameters: params, Run: capture}, {Name: "ws_create", Run: capture}}
	})
	input := ChatRequest{UserID: "u", UserRole: "admin", HostID: "h"}
	tools := s.localTools(ctx, input)
	step := func(name string) map[string]any { return map[string]any{"tool": name, "arguments": map[string]any{}} }
	plan := map[string]any{"steps": []any{step("code_write"), step("run_test")}}
	_, err, card := s.invokeTool(ctx, "u", input, planToolName, plan, tools)
	if err != nil || card.Token == "" || len(got) != 0 {
		t.Fatalf("expected one confirmation: %v", err)
	}
	if _, err := s.ConfirmAction(WithActiveWorkspace(context.Background(), "ws-2"), "u", "admin", card.Token); err != nil || strings.Join(got, ",") != "ws-1,ws-1" {
		t.Fatalf("plan moved while waiting: %v %v", got, err)
	}
	plan["steps"] = []any{step("ws_create"), step("code_write")}
	if _, err, card := s.invokeTool(ctx, "u", input, planToolName, plan, tools); err == nil || card.Token != "" {
		t.Error("accepted an implicit write to the old project after a future workspace switch")
	}
}

func TestPlanRunsStepsInOrderAfterOneConfirmation(t *testing.T) {
	ctx := context.Background()
	service := NewService(streamTestDB(t), Config{})
	var order []string
	params := map[string]any{"type": "object", "properties": map[string]any{"hostId": map[string]any{"type": "string"}}}
	edit := LocalTool{Name: "edit", Parameters: params,
		Prepare: func(_ context.Context, call LocalCall) (string, map[string]any, error) {
			arguments := map[string]any{"hostId": call.Arguments["hostId"], "pinned": "v1"}
			return "diff for " + call.HostID, arguments, nil
		},
		Run: func(_ context.Context, call LocalCall) (any, error) {
			if call.Arguments["pinned"] != "v1" {
				return nil, errors.New("prepared arguments were not kept")
			}
			order = append(order, "edit@"+call.HostID)
			return "ok", nil
		}}
	restart := LocalTool{Name: "restart", Parameters: params, RiskFor: func(map[string]any) string { return "L3" }, Run: func(_ context.Context, call LocalCall) (any, error) {
		order = append(order, "restart@"+call.HostID)
		if call.HostID == "bad" {
			return nil, errors.New("unit failed")
		}
		return "active", nil
	}}
	read := LocalTool{Name: "read", ReadOnly: true, Parameters: params, Run: restart.Run}
	service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{edit, restart, read}
	})
	input := ChatRequest{UserID: "u1", UserRole: "admin", HostID: "web01"}
	tools := service.localTools(ctx, input)
	plan := func(steps ...map[string]any) map[string]any {
		raw := make([]any, len(steps))
		for i := range steps {
			raw[i] = steps[i]
		}
		return map[string]any{"title": "fix", "steps": raw}
	}

	if _, err, _ := service.invokeTool(ctx, "u1", input, planToolName, plan(map[string]any{"tool": "read", "arguments": map[string]any{}}), tools); err == nil {
		t.Fatal("read-only steps belong outside the plan")
	}
	_, err, confirmation := service.invokeTool(ctx, "u1", input, planToolName, plan(
		map[string]any{"tool": "edit", "arguments": map[string]any{}, "why": "raise limit"},
		map[string]any{"tool": "restart", "arguments": map[string]any{}},
	), tools)
	if err != nil || confirmation.Token == "" {
		t.Fatalf("plan should be one confirmation: %v", err)
	}
	if confirmation.Risk != "L3" || !strings.Contains(confirmation.Summary, "diff for web01") || !strings.Contains(confirmation.Summary, "raise limit") {
		t.Fatalf("summary/risk = %s %q", confirmation.Risk, confirmation.Summary)
	}
	if len(order) != 0 {
		t.Fatal("nothing runs before approval")
	}
	result, err := service.ConfirmAction(ctx, "u1", "admin", confirmation.Token)
	if err != nil || result["status"] != "success" || strings.Join(order, ",") != "edit@web01,restart@web01" {
		t.Fatalf("result=%v err=%v order=%v", result, err, order)
	}

	// A read-only step after a change is a verification inside the plan.
	order = nil
	_, err, confirmation = service.invokeTool(ctx, "u1", input, planToolName, plan(
		map[string]any{"tool": "edit", "arguments": map[string]any{}},
		map[string]any{"tool": "read", "arguments": map[string]any{}, "why": "check"},
	), tools)
	if err != nil || !strings.Contains(confirmation.Summary, "验证") {
		t.Fatalf("verification step: %v %q", err, confirmation.Summary)
	}
	if result, err := service.ConfirmAction(ctx, "u1", "admin", confirmation.Token); err != nil || result["status"] != "success" || strings.Join(order, ",") != "edit@web01,restart@web01" {
		t.Fatalf("check runs after the change: %v %v %v", result, err, order)
	}

	order = nil
	_, _, confirmation = service.invokeTool(ctx, "u1", input, planToolName, plan(
		map[string]any{"tool": "restart", "arguments": map[string]any{"hostId": "bad"}},
		map[string]any{"tool": "edit", "arguments": map[string]any{}},
	), tools)
	result, _ = service.ConfirmAction(ctx, "u1", "admin", confirmation.Token)
	steps := result["result"].(map[string]any)["steps"].([]map[string]any)
	if result["status"] != "failed" || steps[1]["status"] != "skipped" || len(order) != 1 {
		t.Fatalf("a failed step stops the rest: %v %v", result, order)
	}
}

func TestPlanAcceptsTheFunctionNameTheModelWasGiven(t *testing.T) {
	ctx := context.Background()
	service := NewService(streamTestDB(t), Config{})
	params := map[string]any{"type": "object", "properties": map[string]any{"hostId": map[string]any{"type": "string"}}}
	edit := LocalTool{Name: "config_edit", Parameters: params, Prepare: func(context.Context, LocalCall) (string, map[string]any, error) { return "diff", nil, nil }, Run: func(context.Context, LocalCall) (any, error) { return "ok", nil }}
	service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{edit} })
	input := ChatRequest{UserID: "u1", UserRole: "admin", HostID: "web01"}
	tools := service.localTools(ctx, input)
	_, err, confirmation := service.invokeTool(ctx, "u1", input, planToolName, map[string]any{"title": "fix", "steps": []any{
		map[string]any{"tool": providerFunctionName("config_edit"), "arguments": map[string]any{}, "why": "write"},
	}}, tools)
	if err != nil || confirmation.Token == "" {
		t.Fatalf("plan with a function name: err=%v confirmation=%+v", err, confirmation)
	}
	if !strings.Contains(confirmation.Summary, "修改文件") || strings.Contains(confirmation.Summary, "config_edit") {
		t.Fatalf("the card shows the tool's internal name: %s", confirmation.Summary)
	}
}
