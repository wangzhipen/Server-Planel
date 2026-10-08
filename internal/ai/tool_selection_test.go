package ai

import "testing"

func TestSelectNamedReadOnlyToolBoundsProviderSchema(t *testing.T) {
	tools := []MCPTool{
		{Name: "host.info", ReadOnly: true},
		{Name: "monitor.current", ReadOnly: true},
		{Name: "service.restart", ReadOnly: false},
	}
	selected := selectNamedReadOnlyTool(ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "检查 web01，必须调用 host.info 再回答"}}}, tools)
	if len(selected) != 1 || selected[0].Name != "host.info" {
		t.Fatalf("selected tools = %#v", selected)
	}
	for _, prompt := range []string{"解释 service.restart 的用途", "必须调用 host.info 和 monitor.current", "必须调用 host.info 并执行 service.restart"} {
		selected = selectNamedReadOnlyTool(ChatRequest{Messages: []ChatMessage{{Role: "user", Content: prompt}}}, tools)
		if len(selected) != len(tools) {
			t.Fatalf("%q changed tool scope: %#v", prompt, selected)
		}
	}
}

func TestForcedReadOnlyToolChoiceRequiresExplicitSingleReadOnlyTool(t *testing.T) {
	host := MCPTool{Name: "host.info", ReadOnly: true}
	input := ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "必须调用 host.info 查询 web01"}}}
	if got := forcedReadOnlyToolChoice(input, []MCPTool{host}); got != "host.info" {
		t.Fatalf("forced choice = %q", got)
	}
	for _, tc := range []struct {
		input ChatRequest
		tools []MCPTool
	}{
		{ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "查询 web01"}}}, []MCPTool{host}},
		{input, []MCPTool{host, {Name: "monitor.current", ReadOnly: true}}},
		{ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "必须调用 service.restart"}}}, []MCPTool{{Name: "service.restart", ReadOnly: false}}},
	} {
		if got := forcedReadOnlyToolChoice(tc.input, tc.tools); got != "" {
			t.Fatalf("unexpected forced choice = %q", got)
		}
	}
}
