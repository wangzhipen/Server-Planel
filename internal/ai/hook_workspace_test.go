package ai

import (
	"context"
	"testing"
)

// Acceptance 2026-11-23 (bug 23): hooks and the workspace settings file
// apply to a workspace the AI opened itself, not only to one picked in the
// composer.
func TestHookScopeFollowsToolWorkspace(t *testing.T) {
	scope := &hookScope{userID: "u1", role: "admin"}
	ctx := withHookScope(context.Background(), scope)

	called := withToolWorkspace(ctx, map[string]any{"workspaceId": "ws_abc", "path": "a.go"})
	if ActiveWorkspace(called) != "ws_abc" || hookScopeFrom(called).workspaceID != "ws_abc" {
		t.Fatalf("call workspace %q, hook workspace %q", ActiveWorkspace(called), hookScopeFrom(called).workspaceID)
	}
	if scope.workspaceID != "" {
		t.Fatal("a single call must not change the run's own scope")
	}
	if same := withToolWorkspace(ctx, map[string]any{"path": "a.go"}); same != ctx {
		t.Fatal("a call without a workspace keeps the context")
	}

	adoptOpenedWorkspace(ctx, map[string]any{"workspace": Workspace{ID: "ws_opened"}, "next": "x"})
	if scope.workspaceID != "ws_opened" {
		t.Fatalf("opened workspace not adopted: %q", scope.workspaceID)
	}
	adoptOpenedWorkspace(ctx, map[string]any{"workspace": Workspace{ID: "ws_second"}})
	if scope.workspaceID != "ws_opened" {
		t.Fatal("a run keeps the first workspace it adopted")
	}
}
