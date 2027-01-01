package ai

import (
	"context"
	"testing"
)

func TestPlanStopsAtUnverifiedChange(t *testing.T) {
	ctx := context.Background()
	s := NewService(streamTestDB(t), Config{})
	for _, tc := range []struct {
		name         string
		verify, pass bool
		result       map[string]any
	}{
		{"failed verification", false, true, nil}, {"failed probe", true, false, nil}, {"pending task", true, true, map[string]any{"taskId": "t", "pending": true}}, {"verified", true, true, nil},
		{"started task", true, true, map[string]any{"taskId": "t", "started": true}},
		{"running job", true, true, map[string]any{"jobId": "j", "status": "running"}},
		{"job id only", true, true, map[string]any{"jobId": "j"}},
		{"failed task", true, true, map[string]any{"taskId": "t", "state": "failed"}},
		{"failed result", true, true, map[string]any{"success": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran := 0
			mutate := LocalTool{Name: "mutate", Risk: "L2", Run: func(context.Context, LocalCall) (any, error) { ran++; return tc.result, nil }, Verify: func(context.Context, LocalCall, any) Verification {
				return Verification{OK: tc.verify, Detail: "receipt"}
			}}
			check := LocalTool{Name: "panel_verify_action", ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) { return map[string]any{"passed": tc.pass}, nil }}
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{mutate, check} })
			in := ChatRequest{UserID: "u", UserRole: "admin", HostID: "h"}
			steps := []any{}
			for _, name := range []string{"mutate", "panel_verify_action", "mutate"} {
				steps = append(steps, map[string]any{"tool": name, "arguments": map[string]any{}})
			}
			_, err, card := s.invokeTool(ctx, "u", in, planToolName, map[string]any{"steps": steps}, s.localTools(ctx, in))
			if err != nil || card.Token == "" || ran != 0 {
				t.Fatalf("pre-approval %v ran=%d", err, ran)
			}
			result, err := s.ConfirmAction(ctx, "u", "admin", card.Token)
			if err != nil {
				t.Fatal(err)
			}
			receipts := result["result"].(map[string]any)["steps"].([]map[string]any)
			if tc.name == "verified" {
				if result["status"] != "success" || ran != 2 {
					t.Fatalf("valid plan %v runs=%d", result, ran)
				}
			} else if result["status"] == "success" || ran != 1 || receipts[2]["status"] != "skipped" || receipts[0]["verification"] != "receipt" {
				t.Fatalf("status=%v writes=%d last=%v", result["status"], ran, receipts[2]["status"])
			}
		})
	}
}

func TestPlanRespectsStepPolicy(t *testing.T) {
	ctx := context.Background()
	in := ChatRequest{UserID: "u", UserRole: "admin", HostID: "h", Autonomy: "auto"}
	for _, tc := range []struct {
		name           string
		always, pinned bool
		rule           string
	}{
		{"always", true, false, ""}, {"pinned", false, true, ""}, {"ask", false, false, RuleAsk}, {"denied", false, false, RuleDeny}, {"automatic", false, false, ""}, {"changed", true, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := currentSystemRules()
			defer systemRules.Store(previous)
			if tc.rule != "" {
				SetSystemRules([]SystemRuleLine{{Rule: "mutate", Action: tc.rule}})
			}
			s := NewService(streamTestDB(t), Config{})
			calls := 0
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
				return []LocalTool{{Name: "mutate", AlwaysAsk: tc.always, Pinned: func(args map[string]any) bool { return tc.pinned && args["path"] == "chosen" }, Run: func(context.Context, LocalCall) (any, error) { calls++; return "done", nil }}}
			})
			plan := map[string]any{"steps": []any{map[string]any{"tool": "mutate", "arguments": map[string]any{"path": "chosen"}}}}
			_, err, card := s.invokeTool(ctx, "u", in, planToolName, plan, s.localTools(ctx, in))
			switch tc.name {
			case "automatic":
				if err != nil || calls != 1 || card.Token != "" {
					t.Fatalf("automatic calls=%d error=%v", calls, err)
				}
			case "denied":
				if err == nil || calls != 0 || card.Token != "" {
					t.Fatalf("denied calls=%d error=%v", calls, err)
				}
			default:
				if err != nil || calls != 0 || card.Token == "" {
					t.Fatalf("expected confirmation before step, calls=%d error=%v", calls, err)
				}
				if tc.name == "changed" {
					SetSystemRules([]SystemRuleLine{{Rule: "mutate", Action: RuleDeny}})
				}
				result, err := s.ConfirmAction(ctx, "u", "admin", card.Token)
				if err != nil {
					t.Fatal(err)
				}
				if tc.name == "changed" {
					if calls != 0 || result["status"] != "failed" {
						t.Fatalf("changed policy, calls=%d result=%v", calls, result)
					}
				} else if calls != 1 || result["status"] != "success" {
					t.Fatalf("after approval calls=%d result=%v", calls, result)
				}
			}
		})
	}
}

func TestPlanTaskReceipts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		value  map[string]any
		passed bool
	}{
		{"panel_api_call", map[string]any{"ok": true, "result": map[string]any{"jobId": "j"}}, false},
		{"panel_api_call", map[string]any{"ok": true, "status": 202}, false},
		{"panel_api_read", map[string]any{"ok": true, "complete": false}, false},
		{"k8s_release", map[string]any{"id": "r", "state": "watching"}, false},
		{"k8s_release", map[string]any{"id": "r", "state": "promoted"}, true},
		{"k8s_build_run", map[string]any{"buildId": "b", "state": "building"}, false},
		{"k8s_build_run", map[string]any{"buildId": "b", "state": "succeeded"}, true},
		{"backup_drill_run", map[string]any{"drillId": "d", "status": "running"}, false},
		{"backup_drill_run", map[string]any{"drillId": "d", "status": "passed", "ok": true}, true},
		{"blueprint_run", map[string]any{"runId": "r", "status": "started"}, false},
		{"panel_api_call", map[string]any{"ok": true, "result": map[string]any{"taskId": "t", "status": "completed"}}, true},
		{"host_job_status", map[string]any{"jobId": "j", "status": "finished", "exitCode": 2}, false},
		{"host_job_status", map[string]any{"jobId": "j", "status": "finished", "exitCode": 0}, true},
		{"host_job_stop", map[string]any{"jobId": "j", "status": "stopped"}, true},
		{"run_command", map[string]any{"jobId": "j", "status": "running"}, false},
		{"run_test", map[string]any{"passed": false}, false},
		{"host_exec", map[string]any{"exitCode": float64(3)}, false},
	} {
		if got := planStepBlocked(tc.name, tc.value, nil); (got == "") != tc.passed {
			t.Errorf("tool=%s value=%v got=%q", tc.name, tc.value, got)
		}
	}
}

func TestPlanAutomaticReceiptsReachNextTurn(t *testing.T) {
	s := NewService(streamTestDB(t), Config{})
	ctx := context.Background()
	in := ChatRequest{UserID: "u", UserRole: "admin", HostID: "h", Autonomy: "auto"}
	calls := 0
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "launch", Run: func(context.Context, LocalCall) (any, error) {
			calls++
			return map[string]any{"jobId": "job", "status": "running"}, nil
		}}}
	})
	step := map[string]any{"tool": "launch", "arguments": map[string]any{}}
	value, err, card := s.invokeTool(ctx, "u", in, planToolName, map[string]any{"steps": []any{step, step}}, s.localTools(ctx, in))
	if err == nil || calls != 1 || card.Token != "" {
		t.Fatalf("launches=%d err=%v", calls, err)
	}
	out := failedToolContent(planToolName, value, err, "safe detail")
	if out["steps"] == nil || out["status"] != "failed" || out["detail"] != "safe detail" {
		t.Fatal(out)
	}
}

func TestControlMCPHonorsRequiredConfirmation(t *testing.T) {
	ctx := context.Background()
	s := NewService(streamTestDB(t), Config{})
	runs := 0
	run := func(context.Context, LocalCall) (any, error) { runs++; return "ok", nil }
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{
			{Name: "always", Risk: "L2", AlwaysAsk: true, Run: run},
			{Name: "pinned", Risk: "L2", Pinned: func(args map[string]any) bool { return args["preview"] == true }, Run: run},
		}
	})
	for _, name := range []string{"always", "pinned"} {
		out, err := s.CallServerToolFor(ctx, MCPToken{ID: "fixture", UserID: "u", Scope: "operate"}, "fixture", "admin", name, map[string]any{"preview": true})
		if err != nil || runs != 0 || out.(map[string]any)["status"] != "pending_approval" {
			t.Fatalf("%s runs=%d err=%v", name, runs, err)
		}
	}
}
