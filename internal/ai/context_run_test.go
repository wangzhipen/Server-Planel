package ai

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestKnownContextWindow(t *testing.T) {
	for _, tc := range []struct {
		model  string
		tokens int
		known  bool
	}{
		{"claude-sonnet-4-5", 200_000, true},
		{"anthropic/claude-opus-4", 200_000, true},
		{"moonshot-v1-32k", 32_000, true},
		{"gpt-4o-mini", 128_000, true},
		{"gpt-4.1", 1_000_000, true},
		{"deepseek-chat", 128_000, true},
		{"qwen-max", 32_000, true},
		{"some-local-model", defaultContextWindow, false},
	} {
		if tokens, known := KnownContextWindow(tc.model); tokens != tc.tokens || known != tc.known {
			t.Errorf("%s: %d %v, want %d %v", tc.model, tokens, known, tc.tokens, tc.known)
		}
	}
}

// What an administrator enters for a model wins over its family.
func TestConfiguredContextWindow(t *testing.T) {
	service := NewService(streamTestDB(t), Config{})
	ctx := context.Background()
	if _, err := service.SetModelRoster(ctx, []RosterModel{{ProviderID: "p1", Model: "claude-sonnet-4", Enabled: true, ContextWindow: 64_000}}); err != nil {
		t.Fatal(err)
	}
	if tokens, source := service.ContextWindow(ctx, "p1", "claude-sonnet-4"); tokens != 64_000 || source != "configured" {
		t.Fatalf("configured: %d %s", tokens, source)
	}
	if tokens, source := service.ContextWindow(ctx, "p2", "claude-sonnet-4"); tokens != 200_000 || source != "family" {
		t.Fatalf("family: %d %s", tokens, source)
	}
	if _, err := service.SetModelRoster(ctx, []RosterModel{{ProviderID: "p1", Model: "m", ContextWindow: 500}}); err == nil {
		t.Fatal("a 500-token window was accepted")
	}
}

func TestContextPlan(t *testing.T) {
	large := newContextPlan("m", 1_000_000)
	if large.working != maxWorkingTokens {
		t.Fatalf("large window not capped: %d", large.working)
	}
	medium := newContextPlan("m", 200_000)
	if medium.working != 150_000-16_384 || medium.foldAt() >= medium.summarizeAt() {
		t.Fatalf("medium: %+v", medium)
	}
	small := newContextPlan("m", 8_192)
	if small.working != 6_144-1_024 {
		t.Fatalf("small: %+v", small)
	}
	if small.budget().RecentChars >= DefaultContextBudget.RecentChars || medium.budget().RecentChars <= DefaultContextBudget.RecentChars {
		t.Fatalf("budgets do not follow the window: small %d medium %d", small.budget().RecentChars, medium.budget().RecentChars)
	}
}

func TestCalibrate(t *testing.T) {
	model := "calibration-test-model"
	if calibrationRatio(model) != 1 {
		t.Fatal("ratio before any report")
	}
	calibrate(model, 1000, 2000)
	if ratio := calibrationRatio(model); ratio != 2 {
		t.Fatalf("first report: %v", ratio)
	}
	calibrate(model, 1000, 1000)
	if ratio := calibrationRatio(model); ratio < 1.6 || ratio > 1.8 {
		t.Fatalf("moving average: %v", ratio)
	}
	calibrate(model, 1000, 100_000) // a gateway counting something else
	calibrate(model, 50, 1000)      // too small to tell
	if ratio := calibrationRatio(model); ratio < 1.6 || ratio > 1.8 {
		t.Fatalf("outliers moved the ratio: %v", ratio)
	}
	plan := newContextPlan(model, 100_000)
	if plain, scaled := newContextPlan("other", 100_000).estimate([]map[string]any{{"role": "user", "content": strings.Repeat("word ", 400)}}), plan.estimate([]map[string]any{{"role": "user", "content": strings.Repeat("word ", 400)}}); scaled <= plain {
		t.Fatalf("estimate not calibrated: %d vs %d", scaled, plain)
	}
}

func TestContextNotes(t *testing.T) {
	rc := newRunContext(newContextPlan("m", 100_000), "user-1", 0)
	result := rc.addNotes(map[string]any{"notes": []any{"站点目录 /srv/site，用 pnpm 构建", "站点目录 /srv/site，用 pnpm 构建", "password=hunter2", "", strings.Repeat("长", 1000)}})
	if result["saved"] != 2 || len(rc.notes) != 2 || strings.Contains(strings.Join(rc.notes, ""), "hunter2") || len([]rune(rc.notes[1])) > maxContextNoteChars+1 {
		t.Fatalf("notes: %v %q", result, rc.notes)
	}
	for i := 0; i < maxContextNotes+5; i++ {
		rc.addNotes(map[string]any{"notes": []any{fmt.Sprintf("事实 %d", i)}})
	}
	if len(rc.notes) != maxContextNotes || rc.notes[len(rc.notes)-1] != fmt.Sprintf("事实 %d", maxContextNotes+4) {
		t.Fatalf("limit: %d %q", len(rc.notes), rc.notes[len(rc.notes)-1])
	}
}

// runMessages is a conversation of history messages followed by rounds of
// tool calls with large results, as streamWithMCP builds it.
func runMessages(rc *runContext, rounds int) []map[string]any {
	messages := []map[string]any{{"role": "system", "content": "system"}, {"role": "user", "content": "建一个站点"}}
	rc.historyEnd = len(messages)
	for round := 0; round < rounds; round++ {
		rc.startRound(len(messages))
		id := fmt.Sprintf("call-%d", round)
		messages = append(messages,
			map[string]any{"role": "assistant", "content": fmt.Sprintf("第 %d 步", round), "tool_calls": []any{map[string]any{"id": id, "type": "function", "function": map[string]any{"name": "ws_read", "arguments": `{"path":"a.go"}`}}}},
			map[string]any{"role": "tool", "tool_call_id": id, "content": fmt.Sprintf("result %d ", round) + strings.Repeat("内容 ", 900)},
		)
	}
	return messages
}

func summaryService(t *testing.T, summaries *int) *Service {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "工作摘要器") {
			t.Errorf("not a work summary request: %.200s", body)
		}
		*summaries++
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":"1. 任务目标：建站。2. 已完成：读了 a.go（第 %d 次摘要）"}}]}`, *summaries)
	}))
	t.Cleanup(upstream.Close)
	return NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
}

// Past three quarters of what a request may carry, earlier rounds become a
// work summary; the newest rounds, the history and the notes stay; the
// summary is stored as a checkpoint; a second compaction replaces the first
// summary in place.
func TestCompactRunSummarizesEarlierRounds(t *testing.T) {
	summaries := 0
	service := summaryService(t, &summaries)
	ctx := WithRequestID(context.Background(), "run-compact-1")
	rc := newRunContext(newContextPlan("test-model", 32_000), "user-1", 0)
	rc.addNotes(map[string]any{"notes": []any{"站点目录 /srv/site"}})
	messages := runMessages(rc, 12)
	before := rc.plan.estimate(messages)
	if before <= rc.plan.summarizeAt() {
		t.Fatalf("test history too small: %d <= %d", before, rc.plan.summarizeAt())
	}
	var out strings.Builder
	next, keepFrom := service.compactRun(ctx, &out, time.Now(), "test", "test-model", rc, messages, []todoItem{{Title: "部署", Status: "pending"}}, len(messages)-2, nil)
	if summaries != 1 || rc.compactions != 1 {
		t.Fatalf("summaries=%d compactions=%d", summaries, rc.compactions)
	}
	// system, question, summary, then six whole rounds.
	if len(next) != 3+keepRecentRounds*2 || next[1]["content"] != "建一个站点" {
		t.Fatalf("messages: %d", len(next))
	}
	summary, _ := next[2]["content"].(string)
	if !strings.Contains(summary, "第 1 次摘要") || !strings.Contains(summary, "站点目录 /srv/site") || !strings.Contains(summary, "部署") {
		t.Fatalf("summary message: %s", summary)
	}
	if first, _ := next[3]["content"].(string); first != "第 6 步" || next[3]["role"] != "assistant" {
		t.Fatalf("first kept round: %v", next[3])
	}
	if keepFrom != len(next)-2 || rc.historyEnd != 3 || len(rc.roundStarts) != keepRecentRounds || rc.roundStarts[0] != 3 {
		t.Fatalf("keepFrom=%d historyEnd=%d starts=%v", keepFrom, rc.historyEnd, rc.roundStarts)
	}
	if after := rc.plan.estimate(next); after >= before {
		t.Fatalf("not smaller: %d -> %d", before, after)
	}
	if !strings.Contains(out.String(), `"status":"context_compacted"`) {
		t.Fatalf("not announced: %s", out.String())
	}
	checkpoint, ok := service.latestCheckpoint(context.Background(), "user-1", "run-compact-1")
	if !ok || checkpoint.Seq != 1 || !strings.Contains(checkpoint.Summary, "建站") || len(checkpoint.Notes) != 1 {
		t.Fatalf("checkpoint: %+v %v", checkpoint, ok)
	}
	if _, ok := service.latestCheckpoint(context.Background(), "user-2", "run-compact-1"); ok {
		t.Fatal("another user's checkpoint was read")
	}
	if note := checkpointNote(checkpoint); !strings.Contains(note, "建站") || !strings.Contains(note, "站点目录 /srv/site") {
		t.Fatalf("checkpoint note: %s", note)
	}

	// More rounds, then a second compaction.
	for round := 12; round < 20; round++ {
		rc.startRound(len(next))
		id := fmt.Sprintf("call-%d", round)
		next = append(next,
			map[string]any{"role": "assistant", "content": fmt.Sprintf("第 %d 步", round), "tool_calls": []any{map[string]any{"id": id, "type": "function", "function": map[string]any{"name": "ws_read", "arguments": `{}`}}}},
			map[string]any{"role": "tool", "tool_call_id": id, "content": strings.Repeat("内容 ", 900)},
		)
	}
	again, _ := service.compactRun(ctx, &out, time.Now(), "test", "test-model", rc, next, nil, len(next)-2, nil)
	if summaries != 2 || len(again) != 3+keepRecentRounds*2 {
		t.Fatalf("second: summaries=%d len=%d", summaries, len(again))
	}
	if text, _ := again[2]["content"].(string); !strings.Contains(text, "第 2 次摘要") || strings.Contains(text, "第 1 次摘要") {
		t.Fatalf("summary not replaced in place: %s", text)
	}
	if checkpoint, _ := service.latestCheckpoint(context.Background(), "user-1", "run-compact-1"); checkpoint.Seq != 2 {
		t.Fatalf("second checkpoint seq %d", checkpoint.Seq)
	}
}

// Below the summary point, or with too few rounds, nothing changes.
func TestCompactRunLeavesSmallRunsAlone(t *testing.T) {
	summaries := 0
	service := summaryService(t, &summaries)
	rc := newRunContext(newContextPlan("test-model", 1_000_000), "user-1", 0)
	messages := runMessages(rc, 12)
	if next, _ := service.compactRun(context.Background(), io.Discard, time.Now(), "test", "test-model", rc, messages, nil, 0, nil); len(next) != len(messages) || summaries != 0 {
		t.Fatalf("large window compacted: %d summaries", summaries)
	}
	rc = newRunContext(newContextPlan("test-model", 4_000), "user-1", 0)
	messages = runMessages(rc, keepRecentRounds+minSummaryRounds-1)
	if next, _ := service.compactRun(context.Background(), io.Discard, time.Now(), "test", "test-model", rc, messages, nil, 0, nil); len(next) != len(messages) || summaries != 0 {
		t.Fatalf("too few rounds compacted: %d summaries", summaries)
	}
}

// When the summary cannot be written, earlier results are cut instead and
// the run goes on.
func TestCompactRunFallsBackToShrinking(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	defer upstream.Close()
	var stages []string
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true, Trace: func(_ context.Context, event TraceEvent) { stages = append(stages, event.Stage) }})
	rc := newRunContext(newContextPlan("test-model", 32_000), "user-1", 0)
	messages := runMessages(rc, 12)
	before := rc.plan.estimate(messages)
	next, _ := service.compactRun(context.Background(), io.Discard, time.Now(), "test", "test-model", rc, messages, nil, 0, nil)
	if rc.compactions != 0 || len(next) != len(messages) || rc.plan.estimate(next) >= before || !strings.Contains(strings.Join(stages, ","), "context_summary_failed") {
		t.Fatalf("compactions=%d stages=%v", rc.compactions, stages)
	}
}

// A run continued after a pause or restart is told its last work summary.
func TestResumedRunGetsItsCheckpoint(t *testing.T) {
	s := storedRunService(t)
	started := make(chan struct{})
	request := &ChatRequest{ConversationID: "c", Messages: []ChatMessage{{Role: "user", Content: "长任务"}}}
	run, _ := s.StartRecordedRun(context.Background(), RunMeta{RunID: "cp", UserID: "u1", ConversationID: "c", Request: request}, false, nil, func(ctx context.Context, out io.Writer) error {
		rc := newRunContext(newContextPlan("m", 32_000), "u1", 0)
		rc.summary = "已建好 /srv/site 的骨架，下一步写首页"
		rc.addNotes(map[string]any{"notes": []any{"构建命令 pnpm build"}})
		s.saveCheckpoint(WithRequestID(ctx, "cp"), rc, nil, 9000, 3000)
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	<-started
	if err := s.PauseRun("u1", "cp"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, run)
	_, resumed, err := s.ResumeRequest(context.Background(), "u1", "cp")
	if err != nil {
		t.Fatal(err)
	}
	last := resumed.Messages[len(resumed.Messages)-1].Content
	if !strings.Contains(last, "下一步写首页") || !strings.Contains(last, "pnpm build") {
		t.Fatalf("resume note without the checkpoint: %s", last)
	}
}

// context_note is answered by the panel itself (no MCP call), and every
// model request is preceded by a context event.
func TestContextNoteToolAndContextEvent(t *testing.T) {
	calls, ran := 0, 0
	var second string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if calls == 1 {
			_, _ = io.WriteString(w, strings.ReplaceAll(toolStream("tool_calls", `"{\"notes\":[\"站点在 /srv/site\"]}"`), `"host_diagnose"`, `"context_note"`))
			return
		}
		second = string(body)
		_, _ = io.WriteString(w, answerStream("记好了"))
	}))
	defer upstream.Close()
	out, err := hostTurn(t, cutOffTestService(t, upstream.URL, func() { ran++ }))
	if err != nil || calls != 2 || ran != 0 || !strings.Contains(out, "记好了") {
		t.Fatalf("err=%v calls=%d ran=%d", err, calls, ran)
	}
	if strings.Count(out, `"type":"context"`) != 2 || !strings.Contains(out, `"working":`) {
		t.Fatalf("context events: %s", out)
	}
	if !strings.Contains(second, `\"saved\":1`) {
		t.Fatalf("note result not sent back: %.400s", second)
	}
}

// A context size chosen in the composer is used as given, within bounds.
func TestChosenContextPlan(t *testing.T) {
	plan := chosenContextPlan("m", 1_000_000)
	if plan.window != 1_000_000 || plan.working != 750_000-16_384 {
		t.Fatalf("1M: %+v", plan)
	}
	if small := chosenContextPlan("m", 100); small.window != minChosenWindow {
		t.Fatalf("below the floor: %+v", small)
	}
	if large := chosenContextPlan("m", 1<<40); large.window != maxChosenWindow {
		t.Fatalf("above the ceiling: %+v", large)
	}
}

// Acceptance 2026-11-23 (bug 38): continuing a failed run whose request id
// is still held elsewhere goes on under a new id instead of failing at once
// as a duplicate request.
func TestResumeWhileOldRequestHeld(t *testing.T) {
	s := storedRunService(t)
	request := &ChatRequest{ConversationID: "c", Messages: []ChatMessage{{Role: "user", Content: "任务"}}}
	run, _ := s.StartRecordedRun(context.Background(), RunMeta{RunID: "held", UserID: "u1", ConversationID: "c", Request: request}, false, nil, func(ctx context.Context, out io.Writer) error {
		return ErrProviderUnavailable
	})
	waitDone(t, run)
	_, resumed, err := s.ResumeRequest(context.Background(), "u1", "held")
	if err != nil || resumed.RequestID != "held" {
		t.Fatalf("a free id is kept: %q %v", resumed.RequestID, err)
	}
	if !s.beginRequest("held") {
		t.Fatal("begin")
	}
	defer s.endRequest("held")
	_, resumed, err = s.ResumeRequest(context.Background(), "u1", "held")
	if err != nil || resumed.RequestID == "held" || resumed.RequestID == "" {
		t.Fatalf("a held id must be replaced: %q %v", resumed.RequestID, err)
	}
}
