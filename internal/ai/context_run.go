package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

// Context inside a long run (AG2). A long task sends its whole history with
// every round, so it is kept within the model's window in two steps:
//
//   - past half of what a request may carry, earlier tool results are cut
//     to previews (they have been read and acted on);
//   - past three quarters, the model writes a work summary of the earlier
//     rounds (goal, done, findings, files, open questions, next step), which
//     replaces them. The newest rounds stay whole.
//
// Facts the model recorded with context_note are kept word for word through
// every summary. Each summary is stored as a checkpoint of the run, so a run
// continued after a restart starts from it instead of from nothing.

const (
	contextNoteToolName = "context_note"
	maxContextNotes     = 40
	maxContextNoteChars = 400
	// keepRecentRounds stay whole when earlier rounds are summarized.
	keepRecentRounds = 6
	// minSummaryRounds is the fewest earlier rounds worth summarizing.
	minSummaryRounds = 2
	workSummaryChars = 60_000
)

var checkpointTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_run_checkpoints (run_id TEXT NOT NULL, seq INTEGER NOT NULL, user_id TEXT NOT NULL, summary TEXT NOT NULL, todos TEXT NOT NULL, notes TEXT NOT NULL, tokens_before BIGINT NOT NULL, tokens_after BIGINT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY (run_id, seq))`,
}

func init() { extensionTables = append(extensionTables, checkpointTables...) }

const workSummaryInstruction = `你是长任务的工作摘要器。下面是一个 AI 助手在执行任务时较早的若干轮工作记录（它的说明、调用的工具和工具结果）。把它压缩成一份供它继续工作的摘要（不超过 1500 字），使用中文，按以下小节输出：
1. 任务目标：用户要完成什么。
2. 已完成：做过哪些步骤、各自结果（成功 / 失败及原因）。
3. 关键发现：架构、路径、端口、服务、配置、版本、命令等已经确认的事实，写具体值。
4. 改动过的文件和对象：路径和改了什么。
5. 未决问题与下一步：还没解决的、正在做的、接下来要做的。
只写记录里出现过的内容，不要编造；不要输出密码、密钥、令牌；不要逐字复述大段日志或代码，代码只保留关键的几行。`

// runContext is what one run tracks about its context.
type runContext struct {
	plan   contextPlan
	userID string
	// historyEnd is where the conversation history (and the work summary,
	// once there is one) ends and this run's rounds begin.
	historyEnd  int
	roundStarts []int
	notes       []string
	summary     string
	compactions int
	// summaryAt is the index of the work summary message, or -1.
	summaryAt int
}

func newRunContext(plan contextPlan, userID string, historyEnd int) *runContext {
	return &runContext{plan: plan, userID: userID, historyEnd: historyEnd, summaryAt: -1}
}

// startRound notes that a round's assistant message is about to be appended
// at index.
func (rc *runContext) startRound(index int) { rc.roundStarts = append(rc.roundStarts, index) }

// contextNoteDefinition is the tool the model records confirmed facts with.
func contextNoteDefinition() map[string]any {
	return map[string]any{"type": "function", "function": map[string]any{
		"name":        contextNoteToolName,
		"description": "记下已经确认、后面还会用到的关键事实（架构、目录、端口、服务名、构建和启动命令、约定、用户的要求）。长任务的上下文会被自动整理压缩，记在这里的内容会原样保留。每条一句话，写具体值；不要记密码和密钥。",
		"parameters": map[string]any{"type": "object", "properties": map[string]any{
			"notes": map[string]any{"type": "array", "description": "要记下的事实，每条一句话", "items": map[string]any{"type": "string"}},
		}, "required": []string{"notes"}},
	}}
}

// addNotes keeps new notes, dropping secrets, duplicates and the oldest
// beyond the limit.
func (rc *runContext) addNotes(arguments map[string]any) map[string]any {
	raw, _ := arguments["notes"].([]any)
	added := 0
	for _, item := range raw {
		text, _ := item.(string)
		text = strings.TrimSpace(text)
		if text == "" || containsSensitiveMemory(text) {
			continue
		}
		text = truncate(text, maxContextNoteChars)
		duplicate := false
		for _, existing := range rc.notes {
			if existing == text {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		rc.notes = append(rc.notes, text)
		added++
	}
	if len(rc.notes) > maxContextNotes {
		rc.notes = rc.notes[len(rc.notes)-maxContextNotes:]
	}
	return map[string]any{"saved": added, "total": len(rc.notes)}
}

// summaryMessage is the text that stands in for the summarized rounds.
func (rc *runContext) summaryMessage(todos []todoItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "（系统提示）为节省上下文，本次任务较早的工作已整理成下面的摘要（第 %d 次整理）。摘要里提到的文件内容可能已经变化，修改前先重新读取。\n\n%s", rc.compactions, strings.TrimSpace(rc.summary))
	if len(rc.notes) > 0 {
		b.WriteString("\n\n已确认的事实（context_note 记录，原样保留）：")
		for _, note := range rc.notes {
			b.WriteString("\n- " + note)
		}
	}
	if open := openTodos(todos); len(open) > 0 {
		b.WriteString("\n\n清单里还没完成的步骤：" + strings.Join(open, "；"))
	}
	return b.String()
}

// workTranscript renders rounds for the summarizer: narration, tool calls
// with short arguments, and shortened results.
func workTranscript(previous string, notes []string, messages []map[string]any) string {
	var b strings.Builder
	if previous != "" {
		b.WriteString("【之前的工作摘要】\n" + previous + "\n\n")
	}
	if len(notes) > 0 {
		b.WriteString("【已确认的事实】\n- " + strings.Join(notes, "\n- ") + "\n\n")
	}
	b.WriteString("【之后的工作记录】\n")
	for _, message := range messages {
		role, _ := message["role"].(string)
		content, _ := message["content"].(string)
		content = strings.TrimSpace(content)
		switch role {
		case "assistant":
			if content != "" {
				b.WriteString("助手：" + truncate(content, 1500) + "\n")
			}
			calls, _ := message["tool_calls"].([]any)
			for _, call := range calls {
				entry, _ := call.(map[string]any)
				function, _ := entry["function"].(map[string]any)
				name, _ := function["name"].(string)
				arguments, _ := function["arguments"].(string)
				b.WriteString("调用工具 " + name + "：" + truncate(arguments, 300) + "\n")
			}
		case "tool":
			if content != "" && !containsSensitiveMemory(content) {
				b.WriteString("工具结果：" + truncate(content, 600) + "\n")
			}
		case "user":
			if content != "" {
				b.WriteString("提示：" + truncate(content, 300) + "\n")
			}
		}
	}
	text := b.String()
	if len(text) > workSummaryChars {
		// Keep the start (the goal and earlier summary) and the most recent part.
		tail := len(text) - workSummaryChars*2/3
		for tail < len(text) && !utf8.RuneStart(text[tail]) {
			tail++
		}
		text = truncate(text, workSummaryChars/3) + "\n…（中间省略）…\n" + text[tail:]
	}
	return text
}

// compactRun replaces the run's earlier rounds with a work summary when the
// request has grown past the plan's summary point. It returns the new
// messages and where tool results stay whole from. When the summary cannot be
// written, earlier results are cut hard instead.
func (s *Service) compactRun(ctx context.Context, output io.Writer, started time.Time, providerID, model string, rc *runContext, messages []map[string]any, todos []todoItem, keepFrom int, tools []any) ([]map[string]any, int) {
	before := rc.plan.estimate(messages) + rc.plan.toolTokens(tools)
	if before <= rc.plan.summarizeAt() || len(rc.roundStarts) < keepRecentRounds+minSummaryRounds {
		return messages, keepFrom
	}
	cut := rc.roundStarts[len(rc.roundStarts)-keepRecentRounds]
	if cut <= rc.historyEnd || cut > len(messages) {
		return messages, keepFrom
	}
	_ = s.emitStatus(ctx, output, started, "context_compacting")
	transcript := workTranscript(rc.summary, rc.notes, messages[rc.historyEnd:cut])
	summaryCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	summary, err := s.summarizeWith(summaryCtx, providerID, model, workSummaryInstruction, transcript)
	cancel()
	if err != nil || strings.TrimSpace(summary) == "" || containsSensitiveMemory(summary) {
		if ctx.Err() == nil && s.cfg.Trace != nil {
			s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: "context_summary_failed", ElapsedMS: time.Since(started).Milliseconds()})
		}
		shrunk, _ := forceShrinkContext(messages, cut)
		return shrunk, keepFrom
	}
	rc.summary = strings.TrimSpace(summary)
	rc.compactions++
	message := map[string]any{"role": "user", "content": rc.summaryMessage(todos)}
	var next []map[string]any
	removed := cut - rc.historyEnd
	if rc.summaryAt >= 0 {
		// The previous summary is replaced in place.
		next = append(append(append([]map[string]any{}, messages[:rc.summaryAt]...), message), messages[cut:]...)
	} else {
		rc.summaryAt = rc.historyEnd
		next = append(append(append([]map[string]any{}, messages[:rc.historyEnd]...), message), messages[cut:]...)
		rc.historyEnd++
		removed--
	}
	starts := rc.roundStarts[:0]
	for _, index := range rc.roundStarts {
		if index >= cut {
			starts = append(starts, index-removed)
		}
	}
	rc.roundStarts = starts
	if keepFrom >= cut {
		keepFrom -= removed
	} else {
		keepFrom = rc.historyEnd
	}
	after := rc.plan.estimate(next) + rc.plan.toolTokens(tools)
	s.saveCheckpoint(ctx, rc, todos, before, after)
	_ = writeEvent(output, streamEvent{Type: "status", Status: "context_compacted", RequestID: requestID(ctx), Result: map[string]any{"before": before, "after": after, "compactions": rc.compactions}})
	return next, keepFrom
}

// toolTokens is what the tool schemas of a request take.
func (p contextPlan) toolTokens(tools []any) int {
	if len(tools) == 0 {
		return 0
	}
	encoded, _ := json.Marshal(tools)
	return int(float64(estimateTokens(string(encoded))) * calibrationRatio(p.model))
}

// contextEvent tells the browser how full the run's context is.
func contextEvent(output io.Writer, rc *runContext, tokens int) error {
	return writeEvent(output, streamEvent{Type: "context", Result: map[string]any{"tokens": tokens, "window": rc.plan.window, "working": rc.plan.working, "compactions": rc.compactions, "notes": len(rc.notes)}})
}

// Checkpoint is a stored work summary of a run.
type Checkpoint struct {
	Seq       int      `json:"seq"`
	Summary   string   `json:"summary"`
	Notes     []string `json:"notes"`
	Todos     string   `json:"todos,omitempty"`
	CreatedAt string   `json:"createdAt"`
}

func (s *Service) saveCheckpoint(ctx context.Context, rc *runContext, todos []todoItem, before, after int) {
	id := requestID(ctx)
	if id == "" || !s.runsStored() {
		return
	}
	notes, _ := json.Marshal(rc.notes)
	todoJSON, _ := json.Marshal(todos)
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = s.db.ExecContext(writeCtx, `INSERT INTO ai_run_checkpoints (run_id, seq, user_id, summary, todos, notes, tokens_before, tokens_after, created_at) VALUES (?, COALESCE((SELECT MAX(seq) FROM ai_run_checkpoints WHERE run_id=?), 0)+1, ?, ?, ?, ?, ?, ?, ?)`, id, id, rc.userID, rc.summary, string(todoJSON), string(notes), before, after, formatTime(time.Now()))
}

// latestCheckpoint is the newest work summary stored for the user's run.
func (s *Service) latestCheckpoint(ctx context.Context, userID, runID string) (Checkpoint, bool) {
	if !s.runsStored() {
		return Checkpoint{}, false
	}
	var checkpoint Checkpoint
	var notes string
	err := s.db.QueryRowContext(ctx, `SELECT seq, summary, todos, notes, created_at FROM ai_run_checkpoints WHERE run_id=? AND user_id=? ORDER BY seq DESC LIMIT 1`, runID, userID).Scan(&checkpoint.Seq, &checkpoint.Summary, &checkpoint.Todos, &notes, &checkpoint.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return Checkpoint{}, false
	}
	_ = json.Unmarshal([]byte(notes), &checkpoint.Notes)
	return checkpoint, true
}

// checkpointNote is what a continued run is told of its last checkpoint.
func checkpointNote(checkpoint Checkpoint) string {
	var b strings.Builder
	b.WriteString("\n此前整理的工作摘要：\n" + strings.TrimSpace(checkpoint.Summary))
	if len(checkpoint.Notes) > 0 {
		b.WriteString("\n已确认的事实：")
		for _, note := range checkpoint.Notes {
			b.WriteString("\n- " + note)
		}
	}
	return b.String()
}
