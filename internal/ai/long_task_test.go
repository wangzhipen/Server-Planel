package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func fastRetries(t *testing.T) {
	saved := retryDelays
	retryDelays = []time.Duration{time.Millisecond}
	t.Cleanup(func() { retryDelays = saved })
}

// todoStream is a turn that calls todo_update with the given items.
func todoStream(items ...todoItem) string {
	encoded, _ := json.Marshal(map[string]any{"items": items})
	quoted, _ := json.Marshal(string(encoded))
	return strings.ReplaceAll(toolStream("tool_calls", string(quoted)), `"host_diagnose"`, `"`+todoToolName+`"`)
}

// A 502 from the model service in the middle of a task is asked again; the
// task carries on instead of failing with "AI provider is unavailable".
func TestBadGatewayMidTaskIsRetried(t *testing.T) {
	fastRetries(t)
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		switch calls {
		case 1:
			writer.Header().Set("Content-Type", "text/event-stream")
			_, _ = writer.Write([]byte(hostToolStream("tool_calls", `"{\"hostId\":\"host-1\"}"`)))
		case 2, 3:
			writer.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(writer, "bad gateway")
		default:
			writer.Header().Set("Content-Type", "text/event-stream")
			_, _ = writer.Write([]byte(answerStream("all good")))
		}
	}))
	defer upstream.Close()
	ran := 0
	service := cutOffTestService(t, upstream.URL, func() { ran++ })
	var output strings.Builder
	err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查主机"}}}, &output)
	if err != nil || calls != 4 || ran != 1 || !strings.Contains(output.String(), "provider_retry") || !strings.Contains(output.String(), "all good") {
		t.Fatalf("err=%v calls=%d ran=%d output=%q", err, calls, ran, output.String())
	}
}

// A 502 that never clears pauses the run, and still ends it after a bounded
// number of tries and waits.
func TestBadGatewayGivesUpAfterRetries(t *testing.T) {
	fastRetries(t)
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		if calls == 1 {
			writer.Header().Set("Content-Type", "text/event-stream")
			_, _ = writer.Write([]byte(hostToolStream("tool_calls", `"{\"hostId\":\"host-1\"}"`)))
			return
		}
		writer.WriteHeader(http.StatusBadGateway)
	}))
	defer upstream.Close()
	service := cutOffTestService(t, upstream.URL, func() {})
	var output strings.Builder
	err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查主机"}}}, &output)
	if !errors.Is(err, ErrProviderRetryBudget) || calls > 2+maxProviderRetries || calls <= 2+providerRetriesPerRound || !strings.Contains(output.String(), `"status":"provider_paused"`) {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

// A long task that stops half way to ask "shall I continue?" is pushed on,
// and finishes in the same turn.
func TestLongTaskDoesNotStopToAskToContinue(t *testing.T) {
	calls := 0
	var nudged bool
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		body, _ := io.ReadAll(request.Body)
		if strings.Contains(string(body), "任务还没有完成") {
			nudged = true
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		switch calls {
		case 1:
			_, _ = writer.Write([]byte(todoStream(todoItem{"写前端", "in_progress"}, todoItem{"写后端", "pending"}, todoItem{"部署", "pending"})))
		case 2:
			_, _ = writer.Write([]byte(answerStream("前端写好了。需要我继续吗？")))
		case 3:
			_, _ = writer.Write([]byte(todoStream(todoItem{"写前端", "done"}, todoItem{"写后端", "done"}, todoItem{"部署", "done"})))
		default:
			_, _ = writer.Write([]byte(answerStream("全部完成")))
		}
	}))
	defer upstream.Close()
	service := cutOffTestService(t, upstream.URL, nil)
	var output strings.Builder
	err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "做一个网站并部署"}}}, &output)
	if err != nil || calls != 4 || !nudged || !strings.Contains(output.String(), "task_continue") || !strings.Contains(output.String(), "全部完成") || !strings.Contains(output.String(), `"toolName":"todo_update"`) {
		t.Fatalf("err=%v calls=%d nudged=%v output=%q", err, calls, nudged, output.String())
	}
}

// Open steps on the checklist earn more rounds than the configured stage size,
// so the task is not cut off with "rounds exhausted".
func TestLongTaskGetsMoreRounds(t *testing.T) {
	SetToolRounds(2)
	t.Cleanup(func() { SetToolRounds(0) })
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		writer.Header().Set("Content-Type", "text/event-stream")
		switch {
		case calls == 1:
			_, _ = writer.Write([]byte(todoStream(todoItem{"检查", "in_progress"}, todoItem{"修复", "pending"})))
		case calls <= 6:
			// Each step checks a different host. Repeating one unchanged
			// observation is covered by TestRepeatedMCPHostStatusConverges.
			_, _ = writer.Write([]byte(hostToolStream("tool_calls", `"{\"hostId\":\"host-`+strconv.Itoa(calls-1)+`\"}"`)))
		case calls == 7:
			_, _ = writer.Write([]byte(todoStream(todoItem{"检查", "done"}, todoItem{"修复", "done"})))
		default:
			_, _ = writer.Write([]byte(answerStream("修好了")))
		}
	}))
	defer upstream.Close()
	ran := 0
	service := cutOffTestService(t, upstream.URL, func() { ran++ })
	var output strings.Builder
	err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "修好主机"}}}, &output)
	if err != nil || calls != 8 || ran != 5 || strings.Contains(output.String(), "rounds_exhausted") || !strings.Contains(output.String(), "rounds_extended") || !strings.Contains(output.String(), "修好了") {
		t.Fatalf("err=%v calls=%d ran=%d output=%q", err, calls, ran, output.String())
	}
}

func TestAsksToContinue(t *testing.T) {
	for text, want := range map[string]bool{
		"第一阶段完成。需要我继续吗？":                     true,
		"前端已经写好，是否继续部署？":                     true,
		"请回复“继续”进入下一阶段。":                     true,
		"Shall I continue with the backend?": true,
		"网站已上线，访问 http://1.2.3.4:8080":       false,
		"磁盘使用率 40%，没有问题。":                    false,
	} {
		if got := asksToContinue(text); got != want {
			t.Errorf("asksToContinue(%q)=%v", text, got)
		}
	}
}

func TestTransientProviderStatus(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   bool
	}{
		{502, "", true}, {503, "", true}, {504, "", true}, {500, "", true}, {529, "overloaded", true},
		{429, "rate limited", true}, {429, "insufficient quota", false}, {429, "余额不足", false},
		{401, "", false}, {400, "", false}, {404, "", false},
	} {
		if got := transientProviderStatus(tc.status, tc.body); got != tc.want {
			t.Errorf("status %d %q: got %v", tc.status, tc.body, got)
		}
	}
}

func TestParseTodos(t *testing.T) {
	items, err := parseTodos(map[string]any{"items": []any{
		map[string]any{"title": "写前端", "status": "completed"},
		map[string]any{"title": " ", "status": "pending"},
		map[string]any{"title": "部署", "status": "running"},
		map[string]any{"title": "验证"},
	}})
	if err != nil || len(items) != 3 || items[0].Status != "done" || items[1].Status != "in_progress" || items[2].Status != "pending" {
		t.Fatalf("items=%v err=%v", items, err)
	}
	if open := openTodos(items); len(open) != 2 {
		t.Fatalf("open=%v", open)
	}
	if _, err := parseTodos(map[string]any{}); err == nil {
		t.Fatal("empty checklist accepted")
	}
}

// Old rounds are shrunk once the loop grows large; the newest stays whole.
func TestShrinkLoopContext(t *testing.T) {
	big := strings.Repeat("x", 100_000)
	messages := []map[string]any{
		{"role": "system", "content": "sys"},
		{"role": "user", "content": "build"},
		{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{"id": "a", "type": "function", "function": map[string]any{"name": "project_write", "arguments": `{"content":"` + big + `"}`}}}},
		{"role": "tool", "tool_call_id": "a", "content": big},
		{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{"id": "b", "type": "function", "function": map[string]any{"name": "host_exec", "arguments": `{}`}}}},
		{"role": "tool", "tool_call_id": "b", "content": big},
	}
	shrinkLoopContext(messages, 4)
	arguments := messages[2]["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)["arguments"].(string)
	if len(arguments) > 1000 || !json.Valid([]byte(arguments)) || len(messages[3]["content"].(string)) > 1000 || len(messages[5]["content"].(string)) != len(big) {
		t.Fatalf("arguments=%d old=%d newest=%d", len(arguments), len(messages[3]["content"].(string)), len(messages[5]["content"].(string)))
	}
}

// A long file read reaches the model as readable text cut in one field, not as
// a cut through escaped JSON, and file reads get far more room than other tools.
func TestBoundedToolResultCutsTheLongField(t *testing.T) {
	code := strings.Repeat("<div class=\"a\">x</div>\n", 3000)
	value := map[string]any{"project": "site", "path": "index.html", "content": code}
	if toolEvidenceLimit("project_read") <= maxToolEvidence || toolEvidenceLimit("list_hosts") != maxToolEvidence {
		t.Fatal("file reads must get a larger limit")
	}
	bounded, ok := boundedToolResult(value, 20000).(map[string]any)
	if !ok || bounded["path"] != "index.html" || bounded["truncated"] != true {
		t.Fatalf("bounded=%v", bounded)
	}
	content, _ := bounded["content"].(string)
	if !strings.HasPrefix(code, content) || len(content) < 10000 {
		t.Fatalf("content kept %d bytes", len(content))
	}
	encoded, _ := marshalPlain(bounded)
	if len(encoded) > 20000 {
		t.Fatalf("encoded %d bytes", len(encoded))
	}
	if value["content"] != code {
		t.Fatal("the original result was changed")
	}
	wrapped := map[string]any{"autoApproved": true, "result": map[string]any{"exitCode": 0, "output": code}}
	inner, _ := boundedToolResult(wrapped, 16000).(map[string]any)["result"].(map[string]any)
	if output, _ := inner["output"].(string); !strings.HasPrefix(code, output) || len(output) < 8000 {
		t.Fatalf("wrapped output kept %d bytes", len(output))
	}
}

// Acceptance 2026-11-23 (bug 36): a stop that asks the user for a host or a
// directory is not pushed on, and a repeated answer is not nudged again.
func TestShouldNudge(t *testing.T) {
	if shouldNudge("第一步做完了。请指定目标主机和一个空目录，我再继续部署。", "", true, 0) {
		t.Fatal("asking for a host and directory must not be nudged")
	}
	if !shouldNudge("已经装好 nginx，接下来配置站点。", "", true, 0) {
		t.Fatal("a half-done task with open steps is pushed on")
	}
	if !shouldNudge("装好了，要我继续配置站点吗？", "", false, 0) {
		t.Fatal("asking whether to go on is pushed on")
	}
	answer := "还缺目标主机，部署不了。"
	if shouldNudge(answer+"", answer, true, 1) {
		t.Fatal("the same answer again must not be nudged")
	}
	if shouldNudge("Which host should I deploy to?", "", true, 0) {
		t.Fatal("an English request for input is a real question")
	}
}
