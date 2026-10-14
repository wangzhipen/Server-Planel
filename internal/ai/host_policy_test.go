package ai

import (
	"context"
	"errors"
	"testing"
)

func TestHostPolicyBlocksToolsAndConfirmations(t *testing.T) {
	ctx := context.Background()
	service := NewService(streamTestDB(t), Config{})
	ran := 0
	change := LocalTool{Name: "change", Parameters: map[string]any{"type": "object", "properties": map[string]any{"hostId": map[string]any{"type": "string"}}}, Run: func(context.Context, LocalCall) (any, error) { ran++; return "ok", nil }}
	read := LocalTool{Name: "read", ReadOnly: true, Parameters: change.Parameters, Run: change.Run}
	service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{change, read} })
	tools := service.localTools(ctx, ChatRequest{UserID: "u1", UserRole: "admin"})
	input := ChatRequest{UserID: "u1", UserRole: "admin", HostID: "web02"}

	// Full access: a change becomes a confirmation card.
	_, err, confirmation := service.invokeTool(ctx, "u1", input, "change", map[string]any{}, tools)
	if err != nil || confirmation.Token == "" {
		t.Fatalf("full access should plan a confirmation: %v", err)
	}
	if _, err := service.SetHostPolicies(ctx, map[string]string{"web02": "readonly", "web01": "bogus"}); err != nil {
		t.Fatal(err)
	}
	if got := service.HostPolicies(ctx); len(got) != 1 || got["web02"] != HostAIReadOnly {
		t.Fatalf("policies = %v", got)
	}
	if _, err, _ := service.invokeTool(ctx, "u1", input, "change", map[string]any{}, tools); !errors.Is(err, ErrHostAIReadOnly) {
		t.Fatalf("read-only host must refuse a change: %v", err)
	}
	if _, err, _ := service.invokeTool(ctx, "u1", input, "read", map[string]any{}, tools); err != nil {
		t.Fatalf("read-only host still allows reads: %v", err)
	}
	// A card created before the switch can no longer run.
	if _, err := service.ConfirmAction(ctx, "u1", "admin", confirmation.Token); !errors.Is(err, ErrHostAIReadOnly) || ran != 1 {
		t.Fatalf("confirmation after the switch must be refused: %v ran=%d", err, ran)
	}
	_, _ = service.SetHostPolicies(ctx, map[string]string{"web02": "off"})
	if _, err, _ := service.invokeTool(ctx, "u1", ChatRequest{UserID: "u1", UserRole: "admin"}, "read", map[string]any{"hostId": "web02"}, tools); !errors.Is(err, ErrHostAIOff) {
		t.Fatalf("off host must refuse reads named by argument: %v", err)
	}
	if _, err := service.CallServerTool(ctx, "u1", "admin", "read", map[string]any{"hostId": "web02"}, false); !errors.Is(err, ErrHostAIOff) {
		t.Fatalf("external MCP clients are bound too: %v", err)
	}
	if _, err, _ := service.invokeTool(ctx, "u1", ChatRequest{UserID: "u1", UserRole: "admin"}, "read", map[string]any{"hostId": "web01"}, tools); err != nil {
		t.Fatalf("other hosts are unaffected: %v", err)
	}
}
