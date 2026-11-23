package ai

import (
	"context"
	"testing"
	"time"
)

// Found in the client acceptance of r422.

// A card keeps the workspace it was shown for: approved later (from the
// transcript, the list or a notification), it must not fall back to another
// workspace.
func TestCardsPinTheRunWorkspace(t *testing.T) {
	inWorkspace := LocalTool{Name: "run_command", Parameters: map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}, "workspaceId": map[string]any{"type": "string"}}}}
	elsewhere := LocalTool{Name: "host_exec", Parameters: map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}}}}
	ctx := WithActiveWorkspace(context.Background(), "ws_picked")
	arguments := map[string]any{"command": "python app.py"}

	pinned := pinWorkspace(ctx, inWorkspace, arguments)
	if pinned["workspaceId"] != "ws_picked" || arguments["workspaceId"] != nil {
		t.Fatalf("pinned %v, original %v", pinned, arguments)
	}
	if named := pinWorkspace(ctx, inWorkspace, map[string]any{"workspaceId": "ws_named"}); named["workspaceId"] != "ws_named" {
		t.Fatalf("a named workspace was replaced: %v", named)
	}
	if other := pinWorkspace(ctx, elsewhere, arguments); other["workspaceId"] != nil {
		t.Fatalf("a tool without workspaces got one: %v", other)
	}
	if none := pinWorkspace(context.Background(), inWorkspace, arguments); none["workspaceId"] != nil {
		t.Fatalf("pinned without a picked folder: %v", none)
	}
}

// A folder picked in a conversation that began about hosts brings the file
// tools up front; asking for sub-agents brings agent_task.
func TestRequestToolsFollowThePickedFolderAndSubAgents(t *testing.T) {
	names := []string{"list_hosts", "panel_overview", "host_query", "host_exec", "web_search", "web_fetch", "host_metrics", "host_metrics_history", "host_diagnose", "config_read", "config_edit", "file_browse", "file_manage", "ws_summary", "code_tree", "code_read", "code_grep", "code_edit", "code_write", "run_command", "agent_task"}
	tools := make([]MCPTool, 0, len(names))
	for _, name := range names {
		tools = append(tools, MCPTool{Name: name, Description: "d"})
	}
	offered := func(input ChatRequest) map[string]bool {
		initial, _ := selectRequestTools(tools, input)
		out := map[string]bool{}
		for _, tool := range initial {
			out[tool.Name] = true
		}
		return out
	}
	history := []ChatMessage{{Role: "user", Content: "查看主机的磁盘和内存"}, {Role: "assistant", Content: "ok"}, {Role: "user", Content: "列出这个工作目录的文件"}}
	if got := offered(ChatRequest{Messages: history}); got["code_write"] {
		t.Fatal("file tools up front without a folder")
	}
	got := offered(ChatRequest{Messages: history, WorkspaceID: "ws_picked"})
	for _, name := range workspaceRequestTools {
		if !got[name] {
			t.Fatalf("%s not offered with a picked folder: %v", name, got)
		}
	}
	if got := offered(ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "先用子代理并行看看有没有类似脚本"}}}); !got["agent_task"] {
		t.Fatalf("agent_task not offered: %v", got)
	}
}

// A turn that stopped on a card has no words to keep, but its tokens count
// toward its conversation (/cost and the task budget).
func TestCardOnlyTurnCountsTowardItsConversation(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	conversation, err := s.CreateConversation(ctx, "u1", "card", "")
	if err != nil {
		t.Fatal(err)
	}
	runCtx, meter := withUsageMeter(ctx)
	meter.observe(map[string]any{"prompt_tokens": float64(1000), "completion_tokens": float64(50), "total_tokens": float64(1050)})
	if err := s.persistAssistant(runCtx, "u1", ChatRequest{ConversationID: conversation.ID}, "m1", "p1", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	spend, err := s.ConversationSpend(ctx, "u1", conversation.ID)
	if err != nil || spend.Tokens != 1050 {
		t.Fatalf("spend %+v %v", spend, err)
	}
}

func TestPlanModeMark(t *testing.T) {
	if inPlanMode(context.Background()) || !inPlanMode(withPlanMode(context.Background())) {
		t.Fatal("plan mode mark")
	}
}
