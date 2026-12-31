package ai

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

func TestConversationBudget(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	conversation, err := s.CreateConversation(ctx, "u1", "budget", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetBudget(ctx, Budget{Currency: "USD", Prices: []ModelPrice{{ProviderID: "p1", Model: "m1", Input: 2, Output: 10}}}); err != nil {
		t.Fatal(err)
	}
	record := func(prompt, completion int64) {
		if err := s.RecordUsage(ctx, usageRecord{UserID: "u1", ConversationID: conversation.ID, ProviderID: "p1", Model: "m1", PromptTokens: sql.NullInt64{Int64: prompt, Valid: true}, CompletionTokens: sql.NullInt64{Int64: completion, Valid: true}, TotalTokens: sql.NullInt64{Int64: prompt + completion, Valid: true}, Success: true, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	record(700_000, 100_000)

	if guard, err := s.taskBudgetGuard(ctx, "u1", ChatRequest{ConversationID: conversation.ID}, "p1", "m1"); guard != nil || err != nil {
		t.Fatal("a guard without a budget")
	}
	if _, err := s.SetConversationBudget(ctx, "u1", conversation.ID, TaskBudget{MaxTokens: -1}); err != ErrTaskBudgetInvalid {
		t.Fatalf("negative: %v", err)
	}
	if _, err := s.SetConversationBudget(ctx, "u2", conversation.ID, TaskBudget{MaxTokens: 10}); err != ErrNotFound {
		t.Fatalf("someone else's: %v", err)
	}
	if _, err := s.SetConversationBudget(ctx, "u1", conversation.ID, TaskBudget{MaxTokens: 1_000_000}); err != nil {
		t.Fatal(err)
	}
	spend, err := s.ConversationSpend(ctx, "u1", conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 0.7M × 2 + 0.1M × 10 = 2.4
	if spend.Tokens != 800_000 || spend.MaxTokens != 1_000_000 || spend.Cost < 2.39 || spend.Cost > 2.41 || spend.Currency != "USD" {
		t.Fatalf("spend: %+v", spend)
	}

	// 80% already: one warning a turn, then the stop once the turn spends
	// the rest.
	guard, err := s.taskBudgetGuard(ctx, "u1", ChatRequest{ConversationID: conversation.ID}, "p1", "m1")
	if err != nil {
		t.Fatal(err)
	}
	meter := &usageMeter{}
	if warn, stop, _ := guard.check(meter); !warn || stop {
		t.Fatalf("first check: warn %v stop %v", warn, stop)
	}
	if warn, stop, _ := guard.check(meter); warn || stop {
		t.Fatal("warned twice")
	}
	meter.observe(map[string]any{"prompt_tokens": float64(150_000), "completion_tokens": float64(60_000), "total_tokens": float64(210_000)})
	warn, stop, now := guard.check(meter)
	if warn || !stop || now.Tokens != 1_010_000 {
		t.Fatalf("after the turn: warn %v stop %v %+v", warn, stop, now)
	}
	entry := budgetEntry("reached", now)
	if entry["percent"].(int) != 101 || entry["cost"] != nil {
		t.Fatalf("entry: %v", entry)
	}

	// A cost ceiling counts priced models only.
	if _, err := s.SetConversationBudget(ctx, "u1", conversation.ID, TaskBudget{MaxCost: 10}); err != nil {
		t.Fatal(err)
	}
	guard, err = s.taskBudgetGuard(ctx, "u1", ChatRequest{ConversationID: conversation.ID}, "p1", "m1")
	if err != nil {
		t.Fatal(err)
	}
	if warn, stop, _ := guard.check(&usageMeter{}); warn || stop {
		t.Fatal("2.4 of 10 is not near the ceiling")
	}
	if entry := budgetEntry("warning", guard.now(&usageMeter{})); entry["maxCost"] != 10.0 || entry["currency"] != "USD" {
		t.Fatalf("cost entry: %v", entry)
	}

	// Sub-agents and headless runs keep their own caps; clearing removes it.
	if guard, err := s.taskBudgetGuard(ctx, "u1", ChatRequest{ConversationID: conversation.ID, Headless: true}, "p1", "m1"); guard != nil || err != nil {
		t.Fatal("headless run guarded")
	}
	if _, err := s.SetConversationBudget(ctx, "u1", conversation.ID, TaskBudget{}); err != nil {
		t.Fatal(err)
	}
	if budget, _ := s.ConversationBudget(ctx, "u1", conversation.ID); budget != (TaskBudget{}) {
		t.Fatalf("cleared: %+v", budget)
	}
}

func TestHeadlessModesAndWorkspaces(t *testing.T) {
	for _, item := range []struct {
		mode     string
		readOnly bool
		want     string
		autonomy string
	}{
		{"", false, PermissionPlan, HeadlessReadOnly},
		{"default", false, PermissionDefault, HeadlessConfirm},
		{"AUTO", false, PermissionAuto, HeadlessAuto},
		{"auto", true, PermissionPlan, HeadlessReadOnly},
	} {
		mode, autonomy, err := headlessAutonomy(item.mode, item.readOnly)
		if err != nil || mode != item.want || autonomy != item.autonomy {
			t.Fatalf("%q: %s %s %v", item.mode, mode, autonomy, err)
		}
	}
	if _, _, err := headlessAutonomy("acceptEdits", false); err != ErrHeadlessMode {
		t.Fatalf("acceptEdits: %v", err)
	}

	s, _ := newTestService(t)
	ctx := context.Background()
	ws, err := s.SaveWorkspace(ctx, Workspace{UserID: "u1", HostID: "h1", Root: "/srv/shop", Owner: "deploy", Git: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{ws.ID, "h1:/srv/shop", "h1:/srv/shop/"} {
		if got, err := s.ResolveWorkspace(ctx, "u1", ref); err != nil || got.ID != ws.ID {
			t.Fatalf("%s: %v %v", ref, got.ID, err)
		}
	}
	for _, ref := range []string{"h2:/srv/shop", "nothing"} {
		if _, err := s.ResolveWorkspace(ctx, "u1", ref); err != ErrWorkspaceNotFound {
			t.Fatalf("%s: %v", ref, err)
		}
	}
	if _, err := s.ResolveWorkspace(ctx, "u2", ws.ID); err != ErrWorkspaceNotFound {
		t.Fatalf("someone else's: %v", err)
	}
	if _, err := s.RunHeadless(ctx, HeadlessRun{UserID: "u1", Prompt: strings.Repeat("x", 20_001)}, nil); err != ErrHeadlessPrompt {
		t.Fatalf("long prompt: %v", err)
	}

	// The sandbox: host workspaces only, inherited by worktrees.
	if _, err := s.SetWorkspaceSandbox(ctx, "u1", ws.ID, "maybe"); err != ErrInvalid {
		t.Fatalf("bad mode: %v", err)
	}
	updated, err := s.SetWorkspaceSandbox(ctx, "u1", ws.ID, SandboxNoNet)
	if err != nil || updated.Sandbox != SandboxNoNet {
		t.Fatalf("set: %+v %v", updated, err)
	}
	tree, err := s.SaveWorktree(ctx, updated, WorktreeRoot(updated, "task"), WorktreeBranchPrefix+"task", nil)
	if err != nil || tree.Sandbox != SandboxNoNet {
		t.Fatalf("worktree: %+v %v", tree, err)
	}
	local, err := s.SaveWorkspace(ctx, Workspace{UserID: "u1", Root: "D:/code", Backend: WorkspaceOnClient, DeviceID: "device-pc-01"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetWorkspaceSandbox(ctx, "u1", local.ID, SandboxOn); err != ErrSandboxClient {
		t.Fatalf("client: %v", err)
	}
}
