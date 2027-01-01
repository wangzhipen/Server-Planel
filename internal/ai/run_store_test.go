package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func storedRunService(t *testing.T) *Service {
	t.Helper()
	service, db := newTestService(t)
	if err := EnsureExtensionSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	service.SetExtensionsReady(true)
	return service
}

func frameOf(value map[string]any) []byte {
	encoded, _ := json.Marshal(value)
	return []byte("data: " + string(encoded) + "\n\n")
}

func waitDone(t *testing.T, run *Run) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := run.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	// The final status is written just before the run is marked done.
	time.Sleep(20 * time.Millisecond)
}

func TestRunIsStoredAndReplayedAfterItLeavesMemory(t *testing.T) {
	s := storedRunService(t)
	s.rememberToolKinds([]MCPTool{{Name: "host_overview", ReadOnly: true}})
	request := &ChatRequest{ConversationID: "c1", Messages: []ChatMessage{{Role: "user", Content: "检查  web01 的磁盘"}}, Images: []string{"data:image/png;base64,AAAA"}}
	run, err := s.StartRecordedRun(context.Background(), RunMeta{RunID: "r1", UserID: "u1", Role: "admin", ConversationID: "c1", Request: request}, false, nil, func(ctx context.Context, out io.Writer) error {
		for _, piece := range []string{"磁", "盘", "正常"} {
			_, _ = out.Write(frameOf(map[string]any{"type": "delta", "content": piece}))
		}
		_, _ = out.Write(frameOf(map[string]any{"type": "tool.started", "toolName": "host_overview"}))
		_, _ = out.Write(frameOf(map[string]any{"type": "tool.completed", "toolName": "host_overview", "status": "success"}))
		_, _ = out.Write(frameOf(map[string]any{"type": "tool_result", "toolName": "todo_update", "status": "success", "result": map[string]any{"items": []string{"a"}}}))
		_, _ = out.Write(frameOf(map[string]any{"type": "delta", "content": "。"}))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, run)
	record, steps, err := s.StoredRun(context.Background(), "u1", "r1")
	if err != nil {
		t.Fatal(err)
	}
	if record.Status != RunDone || record.Title != "检查 web01 的磁盘" || record.Steps != 1 || len(record.Todo) == 0 || record.FinishedAt == nil {
		t.Fatalf("record = %+v", record)
	}
	if strings.Contains(record.request, "base64") {
		t.Fatal("screenshots were stored with the run")
	}
	if len(steps) != 1 || steps[0].Tool != "host_overview" || steps[0].Status != "completed" || steps[0].Mutating {
		t.Fatalf("steps = %+v", steps)
	}
	if _, _, err := s.StoredRun(context.Background(), "u2", "r1"); !errors.Is(err, ErrRunNotFound) {
		t.Fatal("another user read the run")
	}
	// Out of memory (as after a restart): the run is replayed from storage
	// with the answer merged into one piece.
	s.runs.mu.Lock()
	s.runs.items = map[string]*Run{}
	s.runs.mu.Unlock()
	replayed, err := s.FindRun("u1", "r1")
	if err != nil {
		t.Fatal(err)
	}
	frames, _, done, _, _ := replayed.read(0)
	var text strings.Builder
	for _, frame := range frames {
		if event, ok := parseRunFrame(frame.data); ok && event.Type == "delta" {
			text.WriteString(event.Content)
		}
	}
	if !done || text.String() != "磁盘正常。" {
		t.Fatalf("replayed text %q done=%v frames=%d", text.String(), done, len(frames))
	}
	if _, err := s.FindRun("u2", "r1"); !errors.Is(err, ErrRunNotFound) {
		t.Fatal("another user replayed the run")
	}
	history, err := s.RunHistory(context.Background(), "u1", 10)
	if err != nil || len(history) != 1 || history[0].ID != "r1" {
		t.Fatalf("history = %+v %v", history, err)
	}
	if other, _ := s.RunHistory(context.Background(), "u2", 10); len(other) != 0 {
		t.Fatal("history shows another user's runs")
	}
}

func TestRunEndingOnACardIsWaitingAndFailuresAreRecorded(t *testing.T) {
	s := storedRunService(t)
	run, _ := s.StartRecordedRun(context.Background(), RunMeta{RunID: "w", UserID: "u1"}, false, nil, func(ctx context.Context, out io.Writer) error {
		_, _ = out.Write(frameOf(map[string]any{"type": "tool.started", "toolName": "host_service_action"}))
		_, _ = out.Write(frameOf(map[string]any{"type": "confirmation_required", "toolName": "host_service_action", "status": "L2"}))
		return nil
	})
	waitDone(t, run)
	record, steps, _ := s.StoredRun(context.Background(), "u1", "w")
	if record.Status != RunWaiting || record.Waiting != 1 || steps[0].Status != "waiting" || steps[0].Mutating {
		t.Fatalf("record=%+v steps=%+v", record, steps)
	}
	run, _ = s.StartRecordedRun(context.Background(), RunMeta{RunID: "f", UserID: "u1"}, false, func(err error) []byte { return frameOf(map[string]any{"type": "error", "message": err.Error()}) }, func(ctx context.Context, out io.Writer) error {
		return errors.New("provider down")
	})
	waitDone(t, run)
	record, _, _ = s.StoredRun(context.Background(), "u1", "f")
	if record.Status != RunFailed || !strings.Contains(record.Error, "provider down") {
		t.Fatalf("failed record = %+v", record)
	}
}

func TestPausedRunContinuesWithANoteAboutWhatHappened(t *testing.T) {
	s := storedRunService(t)
	s.rememberToolKinds([]MCPTool{{Name: "host_overview", ReadOnly: true}})
	started := make(chan struct{})
	request := &ChatRequest{ConversationID: "c", Messages: []ChatMessage{{Role: "user", Content: "长任务"}}, Regenerate: true}
	run, _ := s.StartRecordedRun(context.Background(), RunMeta{RunID: "p", UserID: "u1", ConversationID: "c", Request: request}, false, nil, func(ctx context.Context, out io.Writer) error {
		_, _ = out.Write(frameOf(map[string]any{"type": "tool.started", "toolName": "host_overview"}))
		_, _ = out.Write(frameOf(map[string]any{"type": "tool.completed", "toolName": "host_overview"}))
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	<-started
	if err := s.PauseRun("u2", "p"); !errors.Is(err, ErrRunNotFound) {
		t.Fatal("another user paused the run")
	}
	if err := s.PauseRun("u1", "p"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, run)
	record, request2, err := s.ResumeRequest(context.Background(), "u1", "p")
	if err != nil || record.Status != RunPaused {
		t.Fatalf("resume: %+v %v", record, err)
	}
	last := request2.Messages[len(request2.Messages)-1].Content
	if request2.Regenerate || request2.RequestID != "p" || !strings.Contains(last, "host_overview") || !strings.Contains(last, "不要重复") {
		t.Fatalf("resumed request %+v", request2)
	}
	// A finished run cannot be continued.
	done, _ := s.StartRecordedRun(context.Background(), RunMeta{RunID: "d", UserID: "u1"}, false, nil, func(ctx context.Context, out io.Writer) error { return nil })
	waitDone(t, done)
	if _, _, err := s.ResumeRequest(context.Background(), "u1", "d"); !errors.Is(err, ErrRunNotResumable) {
		t.Fatalf("finished run resumable: %v", err)
	}
	if _, _, err := s.ResumeRequest(context.Background(), "u2", "p"); !errors.Is(err, ErrRunNotFound) {
		t.Fatal("another user continued the run")
	}
	// Continuing under the same id shows the stored events first.
	resumed, err := s.StartRecordedRun(context.Background(), RunMeta{RunID: "p", UserID: "u1", ConversationID: "c"}, true, nil, func(ctx context.Context, out io.Writer) error {
		_, _ = out.Write(frameOf(map[string]any{"type": "delta", "content": "继续"}))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, resumed)
	frames, _, _, _, _ := resumed.read(0)
	if len(frames) < 3 || frames[0].seq != 1 {
		t.Fatalf("resumed frames %d", len(frames))
	}
	record, _, _ = s.StoredRun(context.Background(), "u1", "p")
	if record.Status != RunDone {
		t.Fatalf("resumed status %s", record.Status)
	}
}

func TestRecoveryContinuesReadOnlyRunsAndStopsInterruptedChanges(t *testing.T) {
	s := storedRunService(t)
	ctx := context.Background()
	now := time.Now()
	insert := func(id string, steps ...RunStep) {
		s.insertRun(ctx, RunMeta{RunID: id, UserID: "u1", Role: "admin", Request: &ChatRequest{Messages: []ChatMessage{{Role: "user", Content: id}}}}, now)
		for _, step := range steps {
			_, _ = s.db.ExecContext(ctx, `INSERT INTO ai_run_steps (run_id,seq,tool,status,mutating,verified,risk,summary,started_at,duration_ms) VALUES (?,?,?,?,?,?,?,?,?,?)`, id, step.Seq, step.Tool, step.Status, boolInt(step.Mutating), "", "", "", formatTime(now), 0)
		}
	}
	insert("read", RunStep{Seq: 1, Tool: "host_overview", Status: "running"})
	insert("done-change", RunStep{Seq: 1, Tool: "host_service_action", Status: "completed", Mutating: true}, RunStep{Seq: 2, Tool: "host_overview", Status: "running"})
	insert("mid-plan", RunStep{Seq: 1, Tool: planToolName, Status: "running", Mutating: !s.toolReadOnly(planToolName)})
	insert("mid-change", RunStep{Seq: 1, Tool: "host_service_action", Status: "running", Mutating: true})
	s.insertRun(ctx, RunMeta{RunID: "no-request", UserID: "u1"}, now)
	resume, attention, err := s.RecoverRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, record := range resume {
		ids[record.ID] = "resume"
	}
	for _, record := range attention {
		ids[record.ID] = "attention"
	}
	if ids["read"] != "resume" || ids["done-change"] != "resume" || ids["mid-plan"] != "attention" || ids["mid-change"] != "attention" || ids["no-request"] != "" {
		t.Fatalf("recovery = %v", ids)
	}
	for id, want := range map[string]string{"read": RunInterrupted, "mid-change": RunAttention, "mid-plan": RunAttention, "no-request": RunFailed} {
		record, _, _ := s.StoredRun(ctx, "u1", id)
		if record.Status != want {
			t.Fatalf("%s status %s, want %s", id, record.Status, want)
		}
	}
	// An interrupted change is never continued automatically: recovery again
	// does not pick it up, and continuing it tells the model to check first.
	resume, _, _ = s.RecoverRuns(ctx)
	if len(resume) != 0 {
		t.Fatalf("second recovery resumed %d runs", len(resume))
	}
	_, request, err := s.ResumeRequest(ctx, "u1", "mid-change")
	if err != nil || !strings.Contains(request.Messages[len(request.Messages)-1].Content, "先用只读工具确认当前状态") {
		t.Fatalf("attention note: %v", err)
	}
}

func TestUnknownToolsCountAsChanges(t *testing.T) {
	s := storedRunService(t)
	if s.toolReadOnly("never_seen") {
		t.Fatal("an unknown tool was treated as read-only")
	}
	if s.toolReadOnly(planToolName) {
		t.Fatal("an interrupted plan can contain an applied change")
	}
	if !s.toolReadOnly("todo_update") {
		t.Fatal("todo_update is bookkeeping")
	}
}

func TestMergeFramesKeepsRichEventsApart(t *testing.T) {
	frames := []runFrame{
		{seq: 1, data: frameOf(map[string]any{"type": "delta", "content": "a"})},
		{seq: 2, data: frameOf(map[string]any{"type": "delta", "content": "b"})},
		{seq: 3, data: frameOf(map[string]any{"type": "delta", "content": "c", "host": "web01"})},
		{seq: 4, data: frameOf(map[string]any{"type": "reasoning", "reasoning": "r"})},
		{seq: 5, data: frameOf(map[string]any{"type": "delta", "content": "d"})},
	}
	merged := mergeFrames(frames)
	if len(merged) != 4 || merged[0].seq != 2 || merged[1].seq != 3 || merged[3].seq != 5 {
		t.Fatalf("merged = %v", merged)
	}
	if event, _ := parseRunFrame(merged[0].data); event.Content != "ab" {
		t.Fatalf("merged text %q", event.Content)
	}
}

func TestCancellingAnOpenStoredRunClosesItForItsOwnerOnly(t *testing.T) {
	s := storedRunService(t)
	ctx := context.Background()
	now := time.Now()
	for id, status := range map[string]string{"paused": RunPaused, "waiting": RunWaiting, "interrupted": RunInterrupted, "done": RunDone, "attention": RunAttention} {
		s.insertRun(ctx, RunMeta{RunID: id, UserID: "u1", Role: "admin", Request: &ChatRequest{Messages: []ChatMessage{{Role: "user", Content: id}}}}, now)
		s.setRunStatus(ctx, id, status, "", status != RunInterrupted)
	}
	// Another user cannot close it, and it stays open.
	if err := s.CancelRun("u2", "paused"); err == nil {
		t.Fatal("another user cancelled the run")
	}
	if record, _, _ := s.StoredRun(ctx, "u1", "paused"); record.Status != RunPaused {
		t.Fatalf("status after foreign cancel %s", record.Status)
	}
	for id, want := range map[string]string{"paused": RunCancelled, "waiting": RunCancelled, "interrupted": RunCancelled, "done": RunDone, "attention": RunAttention} {
		if err := s.CancelRun("u1", id); err != nil {
			t.Fatalf("cancel %s: %v", id, err)
		}
		record, _, _ := s.StoredRun(ctx, "u1", id)
		if record.Status != want || (want == RunCancelled && record.FinishedAt == nil) {
			t.Fatalf("%s status %s, want %s", id, record.Status, want)
		}
	}
	// A cancelled run cannot be continued.
	if _, _, err := s.ResumeRequest(ctx, "u1", "paused"); err == nil {
		t.Fatal("cancelled run resumed")
	}
}

func TestAnsweringTheCardsFinishesTheRunThatWaitedOnThem(t *testing.T) {
	s := storedRunService(t)
	ask := &ChatRequest{ConversationID: "c", Messages: []ChatMessage{{Role: "user", Content: "从我这台电脑检查到 web02 的 443"}}}
	run, _ := s.StartRecordedRun(context.Background(), RunMeta{RunID: "w1", UserID: "u1", ConversationID: "c", Request: ask}, false, nil, func(ctx context.Context, out io.Writer) error {
		_, _ = out.Write(frameOf(map[string]any{"type": "tool.started", "toolName": "local_tcp_check"}))
		_, _ = out.Write(frameOf(map[string]any{"type": "confirmation_required", "toolName": "local_tcp_check", "status": "L1"}))
		return nil
	})
	waitDone(t, run)
	// Another user's waiting run in a conversation with the same id stays.
	other, _ := s.StartRecordedRun(context.Background(), RunMeta{RunID: "w2", UserID: "u2", ConversationID: "c", Request: ask}, false, nil, func(ctx context.Context, out io.Writer) error {
		_, _ = out.Write(frameOf(map[string]any{"type": "tool.started", "toolName": "local_tcp_check"}))
		_, _ = out.Write(frameOf(map[string]any{"type": "confirmation_required", "toolName": "local_tcp_check", "status": "L1"}))
		return nil
	})
	waitDone(t, other)
	answer := &ChatRequest{ConversationID: "c", Messages: []ChatMessage{ask.Messages[0], {Role: "assistant", Content: "需要客户端运行"}, {Role: "user", Content: clientResultsPrefix + "\n\n工具 local_tcp_check 的结果：ok"}}, ClientResults: []ClientToolResult{{Token: "t", OK: true}}}
	next, _ := s.StartRecordedRun(context.Background(), RunMeta{RunID: "w3", UserID: "u1", ConversationID: "c", Request: answer}, false, nil, func(ctx context.Context, out io.Writer) error { return nil })
	waitDone(t, next)
	record, steps, _ := s.StoredRun(context.Background(), "u1", "w1")
	if record.Status != RunDone || record.Waiting != 0 || steps[0].Status != "completed" {
		t.Fatalf("answered run: %+v %+v", record, steps)
	}
	if record, _, _ := s.StoredRun(context.Background(), "u2", "w2"); record.Status != RunWaiting {
		t.Fatalf("u2's run changed: %+v", record)
	}
	// The continuing run is named after the question, not the results.
	if record, _, _ := s.StoredRun(context.Background(), "u1", "w3"); record.Title != "从我这台电脑检查到 web02 的 443" {
		t.Fatalf("title = %q", record.Title)
	}
}
