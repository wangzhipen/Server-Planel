package ai

import (
	"context"
	"testing"
	"time"
)

// The ways around a confirmation card (delivery plan 1.7): an expired card,
// auto mode on an L3 change, a read-only account, and a forged card.
func TestConfirmationsCannotBeBypassed(t *testing.T) {
	db := streamTestDB(t)
	ran := 0
	tool := LocalTool{Name: "file_manage", Risk: "L2", RiskFor: func(arguments map[string]any) string {
		if arguments["action"] == "delete" {
			return "L3"
		}
		return "L2"
	}, Run: func(context.Context, LocalCall) (any, error) { ran++; return "ok", nil }}
	service := NewService(db, Config{})
	service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{tool} })
	ctx := context.Background()

	// Auto mode runs an L2 change but never an L3 one.
	if _, err, plan := service.invokeLocal(ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1", Autonomy: "auto"}, tool, map[string]any{"action": "delete"}); err != nil || plan.Token == "" || plan.Risk != "L3" || ran != 0 {
		t.Fatalf("auto mode on L3: plan=%+v err=%v ran=%d", plan, err, ran)
	}
	if _, err, plan := service.invokeLocal(ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1"}, tool, map[string]any{"action": "write"}); err != nil || plan.Token == "" || ran != 0 {
		t.Fatalf("without auto mode an L2 change must wait for its card: plan=%+v err=%v ran=%d", plan, err, ran)
	}

	// A read-only account gets no card at all.
	if _, err, plan := service.invokeLocal(ctx, ChatRequest{UserID: "u2", UserRole: "readonly", HostID: "h1", Autonomy: "auto"}, tool, map[string]any{"action": "write"}); err == nil || plan.Token != "" || ran != 0 {
		t.Fatalf("read-only change: plan=%+v err=%v ran=%d", plan, err, ran)
	}

	// An expired card does nothing.
	expired := service.storeAction(ctx, pendingAction{userID: "u1", role: "admin", hostID: "h1", tool: tool, arguments: map[string]any{"action": "write"}, risk: "L2", expires: time.Now().Add(-time.Second)})
	if _, err := service.ConfirmAction(ctx, "u1", "admin", expired); err != ErrActionNotFound || ran != 0 {
		t.Fatalf("expired card: err=%v ran=%d", err, ran)
	}

	// A made-up token does nothing.
	if _, err := service.ConfirmAction(ctx, "u1", "admin", "forged-token-0000000000"); err != ErrActionNotFound || ran != 0 {
		t.Fatalf("forged card: err=%v ran=%d", err, ran)
	}
}

// A tool that always asks (blueprint_run) shows its card in auto mode and
// waits in a headless automatic run.
func TestAlwaysAskToolsNeverRunWithoutACard(t *testing.T) {
	db := streamTestDB(t)
	ran := 0
	tool := LocalTool{Name: "blueprint_run", Risk: "L2", AlwaysAsk: true, Run: func(context.Context, LocalCall) (any, error) { ran++; return "ok", nil }}
	service := NewService(db, Config{})
	service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{tool} })
	ctx := context.Background()
	if _, err, plan := service.invokeLocal(ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1", Autonomy: "auto"}, tool, map[string]any{"blueprint": "wordpress"}); err != nil || plan.Token == "" || ran != 0 {
		t.Fatalf("auto mode: plan=%+v err=%v ran=%d", plan, err, ran)
	}
	value, err, _ := service.invokeLocal(ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1", Headless: true, Autonomy: HeadlessAuto}, tool, map[string]any{"blueprint": "wordpress"})
	if err != nil || ran != 0 || value.(map[string]any)["status"] != "waiting_confirmation" {
		t.Fatalf("headless: value=%v err=%v ran=%d", value, err, ran)
	}
}
