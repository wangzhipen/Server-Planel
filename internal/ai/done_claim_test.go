package ai

import "testing"

func TestDoneClaimRecognizesUnbackedChanges(t *testing.T) {
	for _, text := range []string{"文件已删除，放在回收目录里", "已经删除 /tmp/x", "nginx 重启成功", "I have deleted the file"} {
		if !doneClaim.MatchString(text) {
			t.Errorf("%q not recognized", text)
		}
	}
	for _, text := range []string{"磁盘使用 40%，没有问题", "这个文件还没有删除，需要你确认", "nginx 正在运行"} {
		if doneClaim.MatchString(text) {
			t.Errorf("%q wrongly recognized", text)
		}
	}
}

func TestActionResultTurn(t *testing.T) {
	if !actionResultTurn(ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "[操作结果] 已执行"}}}) {
		t.Fatal("action result not seen")
	}
	if actionResultTurn(ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "已经确认过了，直接删掉"}}}) {
		t.Fatal("plain message taken as an action result")
	}
}

func TestRunRecorderCountsTheStreamUsageEvent(t *testing.T) {
	r := &runRecorder{open: map[string]int{}}
	event, ok := parseRunFrame([]byte(`data: {"type":"usage","result":{"promptTokens":10,"completionTokens":4,"totalTokens":14000}}`))
	if !ok {
		t.Fatal("frame not parsed")
	}
	r.apply(event)
	if r.tokens != 14000 {
		t.Fatalf("tokens %d", r.tokens)
	}
}

func TestRunRecorderKeepsWhyAToolFailed(t *testing.T) {
	r := &runRecorder{open: map[string]int{}, steps: []RunStep{{Seq: 1, Tool: "host_query", Status: "failed"}}}
	event, ok := parseRunFrame([]byte(`data: {"type":"tool_result","toolName":"host_query","status":"failed","result":{"error":"MCP tool invocation failed","errorCode":"host_offline","detail":"agent is offline","status":"failed"}}`))
	if !ok {
		t.Fatal("frame not parsed")
	}
	r.apply(event)
	if got := r.steps[0].Summary; got != "host_offline: agent is offline" {
		t.Fatalf("summary %q", got)
	}
	if summarizeFailure([]byte(`not json`)) != "failed" {
		t.Fatal("unreadable result")
	}
}
