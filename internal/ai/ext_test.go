package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func sse(writer http.ResponseWriter, events ...string) {
	writer.Header().Set("Content-Type", "text/event-stream")
	for _, event := range events {
		_, _ = fmt.Fprintf(writer, "data: %s\n\n", event)
	}
}

func TestStreamRecordsReportedUsageAndEnforcesBudget(t *testing.T) {
	var requests []map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		requests = append(requests, payload)
		sse(writer,
			`{"choices":[{"index":0,"delta":{"content":"你好"},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":120,"completion_tokens":30,"total_tokens":150}}`,
			`[DONE]`)
	}))
	defer upstream.Close()
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "m", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	conversation, _ := service.CreateConversation(context.Background(), "u1", "t", "")
	var output strings.Builder
	if err := service.Stream(context.Background(), "u1", ChatRequest{ProviderID: "test", ConversationID: conversation.ID, Messages: []ChatMessage{{Role: "user", Content: "hi"}}}, &output); err != nil {
		t.Fatal(err)
	}
	options, _ := requests[0]["stream_options"].(map[string]any)
	if options["include_usage"] != true {
		t.Fatalf("usage must be requested: %#v", requests[0])
	}
	report, err := service.UsageReport(context.Background(), 7)
	if err != nil || report.MonthTokens != 150 || report.Requests != 1 {
		t.Fatalf("usage report = %+v err=%v", report, err)
	}
	if report.UnpricedModels != 1 || report.MonthCost != 0 || report.Currency != "CNY" {
		t.Fatalf("unpriced report = %+v", report)
	}
	// 120 prompt tokens at 2 per million plus 30 completion tokens at 8.
	if _, err := service.SetBudget(context.Background(), Budget{Currency: "usd", Prices: []ModelPrice{{ProviderID: "test", Model: "m", Input: 2, Output: 8}}}); err != nil {
		t.Fatal(err)
	}
	report, _ = service.UsageReport(context.Background(), 7)
	if want := (120*2.0 + 30*8.0) / 1e6; report.Currency != "USD" || report.UnpricedModels != 0 || report.MonthCost != want || report.Models[0].MonthCost == nil || *report.Models[0].MonthCost != want {
		t.Fatalf("priced report = %+v", report)
	}
	// The month list ends with this month, priced the same way; an older
	// month keeps its own total.
	old := monthStart(time.Now().UTC()).AddDate(0, -2, 0).Add(time.Hour)
	if _, err := service.db.Exec(`INSERT INTO ai_usage_records (id,provider_id,model,prompt_tokens,completion_tokens,total_tokens,latency_ms,streaming,success,error_code,user_id,created_at) VALUES ('old','test','m',1000,0,1000,0,0,1,'','u1',?)`, formatTime(old)); err != nil {
		t.Fatal(err)
	}
	report, _ = service.UsageReport(context.Background(), 7)
	if len(report.Months) != usageMonths {
		t.Fatalf("months = %+v", report.Months)
	}
	last, earlier := report.Months[usageMonths-1], report.Months[usageMonths-3]
	if last.Month != time.Now().UTC().Format("2006-01") || last.Tokens != 150 || last.Cost != (120*2.0+30*8.0)/1e6 || last.Unpriced != 0 {
		t.Fatalf("this month = %+v", last)
	}
	if earlier.Tokens != 1000 || earlier.Requests != 1 || earlier.Cost != 1000*2.0/1e6 {
		t.Fatalf("older month = %+v", earlier)
	}
	// A budget save without prices or currency keeps them.
	if _, err := service.SetBudget(context.Background(), Budget{MonthlyTokens: 100}); err != nil {
		t.Fatal(err)
	}
	if budget := service.Budget(context.Background()); budget.Currency != "USD" || len(budget.Prices) != 1 {
		t.Fatalf("budget save dropped prices: %+v", budget)
	}
	err = service.Stream(context.Background(), "u1", ChatRequest{ProviderID: "test", Messages: []ChatMessage{{Role: "user", Content: "again"}}}, io.Discard)
	if err != ErrBudgetExceeded {
		t.Fatalf("budget not enforced: %v", err)
	}
}

func TestStreamDropsRejectedUsageOptionAndEstimates(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		if _, ok := payload["stream_options"]; ok {
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = writer.Write([]byte(`{"error":{"message":"unknown field stream_options"}}`))
			return
		}
		sse(writer, `{"choices":[{"index":0,"delta":{"content":"一二三四五六七八九十"},"finish_reason":"stop"}]}`, `[DONE]`)
	}))
	defer upstream.Close()
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "m", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	result, err := service.RunTask(context.Background(), TaskRequest{UserID: "u1", Role: "admin", ProviderID: "test", Prompt: "hello"})
	if err != nil || result.Content != "一二三四五六七八九十" {
		t.Fatalf("result = %+v err=%v", result, err)
	}
	if calls != 2 || result.Tokens <= 0 {
		t.Fatalf("calls=%d tokens=%d", calls, result.Tokens)
	}
	if service.wantsUsageOption(reasoningCapabilityKey("test", "m", upstream.URL, "key")) {
		t.Fatal("the rejection must be remembered")
	}
	report, _ := service.UsageReport(context.Background(), 1)
	if report.Days[len(report.Days)-1].Estimated != 1 {
		t.Fatalf("estimated usage must be marked: %+v", report.Days)
	}
}

func TestAnthropicAdapterRunsToolLoop(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/messages" || request.Header.Get("x-api-key") != "key" || request.Header.Get("anthropic-version") == "" || request.Header.Get("Authorization") != "" {
			t.Errorf("bad native request: %s %v", request.URL.Path, request.Header)
		}
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		mu.Lock()
		bodies = append(bodies, payload)
		round := len(bodies)
		mu.Unlock()
		events := []string{`{"type":"message_start","message":{"usage":{"input_tokens":50}}}`}
		if round == 1 {
			events = append(events,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"先看指标。"}}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"`+providerFunctionName("host_metrics")+`","input":{}}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"hostId\":"}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"h1\"}"}}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":20}}`)
		} else {
			events = append(events,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"CPU 正常。"}}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":10}}`)
		}
		events = append(events, `{"type":"message_stop"}`)
		writer.Header().Set("Content-Type", "text/event-stream")
		for _, event := range events {
			_, _ = fmt.Fprintf(writer, "event: x\ndata: %s\n\n", event)
		}
	}))
	defer upstream.Close()
	service := NewService(streamTestDB(t), Config{ProviderID: "claude", BaseURL: upstream.URL + "/v1/messages", Model: "claude-x", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "host_metrics", ReadOnly: true, Description: "metrics", Parameters: map[string]any{"type": "object"}, Run: func(_ context.Context, call LocalCall) (any, error) {
			return map[string]any{"cpu": 3, "host": call.HostID}, nil
		}}}
	})
	png := "data:image/png;base64,iVBORw0KGgo="
	result, err := service.RunTask(context.Background(), TaskRequest{UserID: "u1", Role: "admin", ProviderID: "claude", Prompt: "看看 h1"})
	if err != nil || !strings.Contains(result.Content, "CPU 正常") || len(result.Tools) != 1 || result.Tools[0] != "host_metrics" {
		t.Fatalf("result = %+v err=%v", result, err)
	}
	if result.Tokens != 130 {
		t.Fatalf("tokens = %d, want 50+20+50+10", result.Tokens)
	}
	second := bodies[1]["messages"].([]any)
	last := second[len(second)-1].(map[string]any)
	block := last["content"].([]any)[0].(map[string]any)
	if last["role"] != "user" || block["type"] != "tool_result" || block["tool_use_id"] != "toolu_1" {
		t.Fatalf("tool result not sent natively: %#v", last)
	}
	if bodies[0]["system"] == nil || bodies[0]["tools"] == nil {
		t.Fatalf("system prompt and tools must be native fields: %#v", bodies[0])
	}
	// Images become native image blocks.
	converted := anthropicRequest(map[string]any{"model": "m", "messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "看图"}, map[string]any{"type": "image_url", "image_url": map[string]any{"url": png}}}}}})
	image := converted["messages"].([]map[string]any)[0]["content"].([]any)[1].(map[string]any)
	if image["type"] != "image" || image["source"].(map[string]any)["media_type"] != "image/png" {
		t.Fatalf("image block = %#v", image)
	}
}

func TestPendingActionSurvivesRestartAndHeadlessNeverPlans(t *testing.T) {
	db := streamTestDB(t)
	ran := 0
	tools := func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "host_service_action", Risk: "L2", Description: "restart", Summary: func(map[string]any) string { return "重启 nginx" }, Run: func(context.Context, LocalCall) (any, error) {
			ran++
			return "ok", nil
		}}}
	}
	first := NewService(db, Config{})
	first.SetLocalTools(tools)
	_, err, plan := first.invokeLocal(context.Background(), ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1"}, tools(nil, "", "", "", "")[0], map[string]any{"service": "nginx"})
	if err != nil || plan.Token == "" {
		t.Fatalf("plan = %+v err=%v", plan, err)
	}
	restarted := NewService(db, Config{})
	restarted.SetLocalTools(tools)
	if _, err := restarted.ConfirmAction(context.Background(), "u2", "admin", plan.Token); err != ErrActionDenied {
		t.Fatalf("another user: %v", err)
	}
	result, err := restarted.ConfirmAction(context.Background(), "u1", "admin", plan.Token)
	if err != nil || result["status"] != "success" || result["summary"] != "重启 nginx" || ran != 1 {
		t.Fatalf("confirm after restart = %+v err=%v ran=%d", result, err, ran)
	}
	if _, err := restarted.ConfirmAction(context.Background(), "u1", "admin", plan.Token); err != ErrActionNotFound {
		t.Fatalf("tokens are single use: %v", err)
	}
	_, err, plan = restarted.invokeLocal(context.Background(), ChatRequest{UserID: "u1", UserRole: "admin", Headless: true}, tools(nil, "", "", "", "")[0], nil)
	if err == nil || plan.Token != "" {
		t.Fatal("a headless run must never create a confirmation")
	}
}

func TestImagesAreValidatedAndAttached(t *testing.T) {
	if validImages([]string{"https://example.com/a.png"}) || validImages([]string{"data:text/html;base64,PGI+"}) {
		t.Fatal("only image data URLs are accepted")
	}
	if !validImages([]string{"data:image/jpeg;base64,/9j/4AAQ"}) {
		t.Fatal("jpeg data URL")
	}
	messages := providerMessagesWithImages([]map[string]string{{"role": "system", "content": "s"}, {"role": "user", "content": "看这个"}}, ChatRequest{Images: []string{"data:image/png;base64,iVBORw0KGgo="}})
	parts, ok := messages[1]["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("parts = %#v", messages[1])
	}
}

func TestReportsAndSettingsRoundTrip(t *testing.T) {
	service := NewService(streamTestDB(t), Config{})
	saved, err := service.SaveReport(context.Background(), Report{Kind: "inspection", Title: "巡检", Status: "success", Content: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	items, _ := service.Reports(context.Background(), "inspection", 10)
	if len(items) != 1 || items[0].ID != saved.ID {
		t.Fatalf("reports = %+v", items)
	}
	if none, _ := service.Reports(context.Background(), "incident", 10); len(none) != 0 {
		t.Fatal("kind filter")
	}
	_ = service.SetSetting(context.Background(), "x", map[string]int{"a": 1})
	var value map[string]int
	if err := service.Setting(context.Background(), "x", &value); err != nil || value["a"] != 1 {
		t.Fatalf("setting = %v err=%v", value, err)
	}
	_ = time.Now
}
