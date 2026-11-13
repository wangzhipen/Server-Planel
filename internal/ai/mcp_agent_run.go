package ai

import (
	"context"
	"strings"
)

// The agent run as an MCP server tool (plan A7): an external system starts
// one AI run with its MCP token and reads the result, under the token's own
// rules: its scope, its tool list, its address list, its rate and its audit.
// A token bound to hosts or clusters cannot use it, because a run may look
// across the whole fleet. Without the operate scope (or under an approval
// policy) the run only reads; with it, each change it proposes waits in the
// token owner's "waiting for me" list and never runs by itself.

const agentRunTool = "ai_agent_run"

// agentRunTokenCap bounds one run started from outside.
const agentRunTokenCap = 300_000

func agentRunExposed(token MCPToken) bool {
	return token.allowsTool(agentRunTool) && len(token.Hosts) == 0 && !token.k8sScope(token.Scope == "operate").bound()
}

func agentRunDefinition() ExposedTool {
	return ExposedTool{
		Name:        agentRunTool,
		Description: "Run the panel's AI assistant on a task described in words (for example \"check why web01's disk keeps filling up\") and return its answer. The run reads with the token owner's access; with the operate scope, changes it proposes wait for the owner's confirmation in the panel and never run by themselves. Long runs: pass async=true and poll mcp_task_status.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"prompt": map[string]any{"type": "string", "description": "What the assistant should do, 1-4000 characters."},
				"hostId": map[string]any{"type": "string", "description": "Optional host the task is about."},
			},
			"required": []string{"prompt"},
		},
		ReadOnly: true,
		Risk:     "L1",
	}
}

func (s *Service) runAgentForToken(ctx context.Context, token MCPToken, role string, arguments map[string]any) (any, error) {
	if !agentRunExposed(token) {
		return nil, ErrToolNotExposed
	}
	prompt := strings.TrimSpace(stringArgument(arguments, "prompt"))
	if prompt == "" || len([]rune(prompt)) > 4000 {
		return nil, ErrInvalid
	}
	hostID := stringArgument(arguments, "hostId")
	if hostID != "" {
		if err := s.CheckHostAccess(ctx, []string{hostID}, false); err != nil {
			return nil, err
		}
	}
	autonomy := HeadlessReadOnly
	if token.Scope == "operate" && !token.Approval && !strings.EqualFold(role, "readonly") {
		autonomy = HeadlessConfirm
	}
	result, err := s.RunTask(ctx, TaskRequest{UserID: token.UserID, Role: role, HostID: hostID, ContextType: "mcp-server.agent", Mode: ModeStandard, Prompt: prompt, Autonomy: autonomy, MaxTokens: agentRunTokenCap})
	if err != nil && result.Content == "" {
		return nil, err
	}
	out := map[string]any{"answer": result.Content, "tools": result.Tools, "tokens": result.Tokens, "elapsedMs": result.ElapsedMS, "changes": map[bool]string{true: "proposed changes wait in the owner's waiting list", false: "read only"}[autonomy == HeadlessConfirm]}
	if err != nil {
		out["error"] = err.Error()
	}
	return out, nil
}
