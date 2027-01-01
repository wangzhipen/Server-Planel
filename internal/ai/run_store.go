package ai

// Persistent runs (plan A1). Every run is recorded in ai_runs with its steps
// in ai_run_steps and its events in ai_run_events, so a browser on another
// device, the desktop client or a reload after a panel restart sees the same
// process. When the panel restarts in the middle of a run, the run is marked
// interrupted: it continues by itself when the last step was read-only or had
// finished, and stops for a person when a change was executing.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Run states.
const (
	RunRunning     = "running"
	RunWaiting     = "waiting"     // ended on a confirmation card
	RunDone        = "done"        // finished
	RunFailed      = "failed"      // the work returned an error
	RunCancelled   = "cancelled"   // stopped by the user
	RunPaused      = "paused"      // stopped by the user to continue later
	RunInterrupted = "interrupted" // the panel stopped while it ran; continues by itself
	RunAttention   = "attention"   // a change was executing when the panel stopped
)

const (
	runEventLimit   = 4000 // stored events per run; deltas stop being stored past it
	runFlushEvery   = time.Second
	runHistoryLimit = 50
	runKeepDays     = 30
)

var (
	ErrRunNotResumable = errorText("this AI run cannot be continued")
)

type runFrame struct {
	seq  int
	data []byte
}

// runObserver sees every event a run writes.
type runObserver interface {
	observe(seq int, frame []byte)
}

// RunMeta describes a run when it starts.
type RunMeta struct {
	RunID          string
	UserID         string
	Role           string
	ConversationID string
	HostID         string
	// Kind is "chat", "diagnostic", "task" or "resume".
	Kind  string
	Title string
	// Request is what is needed to continue the run after an interruption.
	Request *ChatRequest
}

// RunStep is one tool call or approved action of a run.
type RunStep struct {
	Seq        int       `json:"seq"`
	Tool       string    `json:"tool"`
	Status     string    `json:"status"`
	Mutating   bool      `json:"mutating"`
	Verified   string    `json:"verified,omitempty"` // "", "completed" or "failed"
	Risk       string    `json:"risk,omitempty"`
	Summary    string    `json:"summary,omitempty"`
	StartedAt  time.Time `json:"startedAt"`
	DurationMS int64     `json:"durationMs"`
}

// RunRecord is a stored run.
type RunRecord struct {
	ID             string          `json:"id"`
	UserID         string          `json:"-"`
	Role           string          `json:"-"`
	ConversationID string          `json:"conversationId,omitempty"`
	HostID         string          `json:"hostId,omitempty"`
	Kind           string          `json:"kind"`
	Title          string          `json:"title"`
	Status         string          `json:"status"`
	Steps          int             `json:"steps"`
	Waiting        int             `json:"waiting"`
	Todo           json.RawMessage `json:"todo,omitempty"`
	Tokens         int64           `json:"tokens"`
	Error          string          `json:"error,omitempty"`
	StartedAt      time.Time       `json:"startedAt"`
	UpdatedAt      time.Time       `json:"updatedAt"`
	FinishedAt     *time.Time      `json:"finishedAt,omitempty"`
	Live           bool            `json:"live"`
	request        string
}

var runTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_runs (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, role TEXT NOT NULL, conversation_id TEXT NOT NULL, host_id TEXT NOT NULL, kind TEXT NOT NULL, title TEXT NOT NULL, status TEXT NOT NULL, steps INTEGER NOT NULL, waiting INTEGER NOT NULL, todo TEXT NOT NULL, tokens BIGINT NOT NULL, error TEXT NOT NULL, request TEXT NOT NULL, started_at TEXT NOT NULL, updated_at TEXT NOT NULL, finished_at TEXT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS ai_runs_user ON ai_runs (user_id, started_at)`,
	`CREATE INDEX IF NOT EXISTS ai_runs_status ON ai_runs (status)`,
	`CREATE TABLE IF NOT EXISTS ai_run_steps (run_id TEXT NOT NULL, seq INTEGER NOT NULL, tool TEXT NOT NULL, status TEXT NOT NULL, mutating INTEGER NOT NULL, verified TEXT NOT NULL, risk TEXT NOT NULL, summary TEXT NOT NULL, started_at TEXT NOT NULL, duration_ms BIGINT NOT NULL, PRIMARY KEY (run_id, seq))`,
	`CREATE TABLE IF NOT EXISTS ai_run_events (run_id TEXT NOT NULL, seq INTEGER NOT NULL, frame TEXT NOT NULL, PRIMARY KEY (run_id, seq))`,
}

func init() { extensionTables = append(extensionTables, runTables...) }

func (s *Service) runsStored() bool { return s.extensions() }

// rememberToolKinds notes which tools only read, so an interrupted run knows
// whether its last step could have changed something.
func (s *Service) rememberToolKinds(tools []MCPTool) {
	if s == nil {
		return
	}
	for _, tool := range tools {
		s.toolKinds.Store(tool.Name, tool.ReadOnly)
	}
}

// toolReadOnly is false for tools it has not seen: unknown means it may
// have changed something.
func (s *Service) toolReadOnly(name string) bool {
	if s == nil {
		return false
	}
	switch name {
	case planToolName, panelBatchName:
		// An automatic plan can commit a step before an interruption.
		// A confirmation event clears Mutating if nothing ran.
		return false
	case "todo_update", "context_note":
		return true
	}
	value, ok := s.toolKinds.Load(name)
	readOnly, _ := value.(bool)
	return ok && readOnly
}

// runRecorder stores what one run does.
type runRecorder struct {
	s     *Service
	id    string
	mu    sync.Mutex
	steps []RunStep
	open  map[string]int // tool name -> index of its running step
	// pending events not yet written; deltas are merged before storing.
	pending  []runFrame
	stored   int
	limited  bool
	todo     json.RawMessage
	tokens   int64
	waiting  int
	lastErr  string
	dirty    bool
	stop     chan struct{}
	stopOnce sync.Once
}

func newRunRecorder(s *Service, id string) *runRecorder {
	r := &runRecorder{s: s, id: id, open: map[string]int{}, stop: make(chan struct{})}
	go func() {
		ticker := time.NewTicker(runFlushEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				r.flush(context.Background())
			case <-r.stop:
				return
			}
		}
	}()
	return r
}

type runEvent struct {
	Type      string          `json:"type"`
	ToolName  string          `json:"toolName"`
	Status    string          `json:"status"`
	Content   string          `json:"content"`
	Reasoning string          `json:"reasoning"`
	Message   string          `json:"message"`
	Token     string          `json:"token"`
	Result    json.RawMessage `json:"result"`
	Usage     *struct {
		Total int64 `json:"totalTokens"`
	} `json:"usage"`
	TotalTokens int64 `json:"totalTokens"`
}

func parseRunFrame(frame []byte) (runEvent, bool) {
	text := strings.TrimSpace(string(frame))
	if !strings.HasPrefix(text, "data: ") {
		return runEvent{}, false
	}
	var event runEvent
	if json.Unmarshal([]byte(strings.TrimPrefix(text, "data: ")), &event) != nil {
		return runEvent{}, false
	}
	return event, true
}

func (r *runRecorder) observe(seq int, frame []byte) {
	event, ok := parseRunFrame(frame)
	r.mu.Lock()
	r.pending = append(r.pending, runFrame{seq: seq, data: frame})
	urgent := ok && event.Type != "delta" && event.Type != "reasoning" && event.Type != "status"
	if ok {
		r.apply(event)
	}
	r.mu.Unlock()
	if urgent {
		r.flush(context.Background())
	}
}

// apply updates the run's steps from one event. Called with the lock held.
func (r *runRecorder) apply(event runEvent) {
	now := time.Now().UTC()
	switch event.Type {
	case "tool.started":
		r.steps = append(r.steps, RunStep{Seq: len(r.steps) + 1, Tool: event.ToolName, Status: "running", Mutating: !r.s.toolReadOnly(event.ToolName), StartedAt: now})
		r.open[event.ToolName] = len(r.steps) - 1
		r.dirty = true
	case "tool.completed", "tool.failed", "confirmation_required":
		index, ok := r.open[event.ToolName]
		if !ok {
			return
		}
		step := &r.steps[index]
		switch event.Type {
		case "tool.completed":
			step.Status = "completed"
		case "tool.failed":
			step.Status = "failed"
		default:
			step.Status, step.Risk = "waiting", event.Status
			// A card means nothing ran yet.
			step.Mutating = false
			r.waiting++
		}
		step.DurationMS = now.Sub(step.StartedAt).Milliseconds()
		delete(r.open, event.ToolName)
		r.dirty = true
	case "verification.completed", "verification.failed":
		for index := len(r.steps) - 1; index >= 0; index-- {
			if r.steps[index].Tool == event.ToolName {
				r.steps[index].Verified = strings.TrimPrefix(event.Type, "verification.")
				break
			}
		}
		r.dirty = true
	case "tool_result":
		if event.ToolName == "todo_update" && len(event.Result) > 0 && len(event.Result) < 16<<10 {
			r.todo = append(json.RawMessage(nil), event.Result...)
			r.dirty = true
		}
		if event.Status == "success" || event.Status == "failed" {
			for index := len(r.steps) - 1; index >= 0; index-- {
				if r.steps[index].Tool == event.ToolName && r.steps[index].Summary == "" {
					if event.Status == "failed" {
						r.steps[index].Summary = summarizeFailure(event.Result)
					} else {
						r.steps[index].Summary = summarizeResult(event.Result)
					}
					r.dirty = true
					break
				}
			}
		}
	case "action_started":
		r.steps = append(r.steps, RunStep{Seq: len(r.steps) + 1, Tool: "confirmed_action", Status: "running", Mutating: true, StartedAt: now})
		r.open["confirmed_action:"+event.Token] = len(r.steps) - 1
		if r.waiting > 0 {
			r.waiting--
		}
		r.dirty = true
	case "action_result":
		key := "confirmed_action:" + event.Token
		if index, ok := r.open[key]; ok {
			step := &r.steps[index]
			step.Status = event.Status
			if step.Status == "success" {
				step.Status = "completed"
			}
			step.DurationMS = now.Sub(step.StartedAt).Milliseconds()
			delete(r.open, key)
		}
		r.dirty = true
	case "usage":
		total := event.TotalTokens
		if event.Usage != nil && event.Usage.Total > total {
			total = event.Usage.Total
		}
		// The stream's usage event carries its totals in Result (AI-03):
		// reading only the fields above left every run at 0 tokens.
		var fields struct {
			TotalTokens int64 `json:"totalTokens"`
		}
		if len(event.Result) > 0 && json.Unmarshal(event.Result, &fields) == nil {
			total = max(total, fields.TotalTokens)
		}
		if total > 0 {
			r.tokens += total
			r.dirty = true
		}
	case "error":
		r.lastErr = truncate(firstNonEmpty(event.Message, event.Status), 300)
		r.dirty = true
	}
}

func summarizeResult(raw json.RawMessage) string {
	var object map[string]any
	if json.Unmarshal(raw, &object) != nil {
		return ""
	}
	for _, key := range []string{"summary", "message", "status"} {
		if text, ok := object[key].(string); ok && strings.TrimSpace(text) != "" {
			return truncate(text, 200)
		}
	}
	return ""
}

// summarizeFailure keeps why a tool failed (its error code and detail), so
// failed steps can be counted and fixed by cause.
func summarizeFailure(raw json.RawMessage) string {
	var object map[string]any
	if json.Unmarshal(raw, &object) != nil {
		return "failed"
	}
	parts := []string{}
	for _, key := range []string{"errorCode", "detail", "error", "message"} {
		if text, ok := object[key].(string); ok && strings.TrimSpace(text) != "" && text != "MCP tool invocation failed" {
			parts = append(parts, strings.TrimSpace(text))
		}
	}
	if len(parts) == 0 {
		return "failed"
	}
	return truncate(strings.Join(parts, ": "), 200)
}

// mergeFrames joins consecutive answer and reasoning pieces so a long
// answer is a few rows, not thousands. The merged row takes the sequence
// number of its last piece.
func mergeFrames(frames []runFrame) []runFrame {
	merged := make([]runFrame, 0, len(frames))
	var kind string
	var text strings.Builder
	var seq int
	emit := func() {
		if kind == "" {
			return
		}
		encoded, _ := json.Marshal(map[string]string{"type": kind, map[string]string{"delta": "content", "reasoning": "reasoning"}[kind]: text.String()})
		merged = append(merged, runFrame{seq: seq, data: []byte("data: " + string(encoded) + "\n\n")})
		kind = ""
		text.Reset()
	}
	for _, frame := range frames {
		event, ok := parseRunFrame(frame.data)
		simple := ok && (event.Type == "delta" || event.Type == "reasoning") && simpleDelta(frame.data)
		if !simple {
			emit()
			merged = append(merged, frame)
			continue
		}
		if kind != event.Type {
			emit()
			kind = event.Type
		}
		if event.Type == "delta" {
			text.WriteString(event.Content)
		} else {
			text.WriteString(event.Reasoning)
		}
		seq = frame.seq
	}
	emit()
	return merged
}

// simpleDelta is a piece that carries nothing but its text, so merging
// loses nothing.
func simpleDelta(frame []byte) bool {
	var object map[string]any
	if json.Unmarshal([]byte(strings.TrimPrefix(strings.TrimSpace(string(frame)), "data: ")), &object) != nil {
		return false
	}
	for key := range object {
		if key != "type" && key != "content" && key != "reasoning" {
			return false
		}
	}
	return true
}

// flush writes pending events and the run's state.
func (r *runRecorder) flush(ctx context.Context) {
	if !r.s.runsStored() {
		return
	}
	r.mu.Lock()
	frames := mergeFrames(r.pending)
	r.pending = nil
	steps := append([]RunStep(nil), r.steps...)
	dirty := r.dirty
	r.dirty = false
	todo, tokens, waiting, lastErr := r.todo, r.tokens, r.waiting, r.lastErr
	r.mu.Unlock()
	if len(frames) == 0 && !dirty {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for _, frame := range frames {
		event, _ := parseRunFrame(frame.data)
		if r.stored >= runEventLimit && (event.Type == "delta" || event.Type == "reasoning") {
			r.limited = true
			continue
		}
		if _, err := r.s.db.ExecContext(writeCtx, `INSERT INTO ai_run_events (run_id,seq,frame) VALUES (?,?,?)`, r.id, frame.seq, string(frame.data)); err == nil {
			r.stored++
		}
	}
	if dirty {
		for _, step := range steps {
			_, _ = r.s.db.ExecContext(writeCtx, `DELETE FROM ai_run_steps WHERE run_id=? AND seq=?`, r.id, step.Seq)
			_, _ = r.s.db.ExecContext(writeCtx, `INSERT INTO ai_run_steps (run_id,seq,tool,status,mutating,verified,risk,summary,started_at,duration_ms) VALUES (?,?,?,?,?,?,?,?,?,?)`, r.id, step.Seq, step.Tool, step.Status, boolInt(step.Mutating), step.Verified, step.Risk, step.Summary, formatTime(step.StartedAt), step.DurationMS)
		}
		_, _ = r.s.db.ExecContext(writeCtx, `UPDATE ai_runs SET steps=?, waiting=?, todo=?, tokens=?, error=?, updated_at=? WHERE id=?`, len(steps), waiting, string(todo), tokens, lastErr, formatTime(time.Now()), r.id)
	}
}

func (r *runRecorder) close() { r.stopOnce.Do(func() { close(r.stop) }) }

// finishStatus is the run's final state from what it did.
func (r *runRecorder) finishStatus(workErr error, cancelled, paused bool) (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case paused:
		return RunPaused, ""
	case cancelled:
		return RunCancelled, ""
	case workErr != nil:
		return RunFailed, truncate(redact(workErr.Error(), ""), 300)
	case r.lastErr != "":
		return RunFailed, r.lastErr
	case r.waiting > 0:
		return RunWaiting, ""
	}
	return RunDone, ""
}

// storedRequest keeps what a continuation needs, without screenshots.
func storedRequest(request *ChatRequest) string {
	if request == nil {
		return ""
	}
	copied := *request
	copied.Images = nil
	copied.ConfirmActions = nil
	copied.Regenerate, copied.ReplaceQuestion = false, ""
	encoded, err := json.Marshal(copied)
	if err != nil || len(encoded) > 512<<10 {
		return ""
	}
	return string(encoded)
}

func runTitle(meta RunMeta) string {
	title := strings.TrimSpace(meta.Title)
	if title == "" && meta.Request != nil {
		for index := len(meta.Request.Messages) - 1; index >= 0; index-- {
			// A turn that answers cards is named after the question, not after
			// the results the client or the panel wrote for the model.
			if content := strings.TrimSpace(meta.Request.Messages[index].Content); meta.Request.Messages[index].Role == "user" && !panelNote(content) {
				title = content
				break
			}
		}
	}
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		title = meta.Kind
	}
	return truncate(title, 120)
}

func (s *Service) insertRun(ctx context.Context, meta RunMeta, started time.Time) {
	if !s.runsStored() {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	kind := firstNonEmpty(meta.Kind, "chat")
	_, _ = s.db.ExecContext(writeCtx, `INSERT INTO ai_runs (id,user_id,role,conversation_id,host_id,kind,title,status,steps,waiting,todo,tokens,error,request,started_at,updated_at,finished_at) VALUES (?,?,?,?,?,?,?,?,0,0,'',0,'',?,?,?,'')`, meta.RunID, meta.UserID, meta.Role, meta.ConversationID, meta.HostID, kind, runTitle(meta), RunRunning, storedRequest(meta.Request), formatTime(started), formatTime(started))
	if request := meta.Request; request != nil && meta.ConversationID != "" && (len(request.ClientResults) > 0 || len(request.ConfirmActions) > 0) {
		// This turn answers the cards an earlier run ended on, so that run
		// stops waiting: it used to stay "waiting" until stopped by hand.
		now := formatTime(started)
		_, _ = s.db.ExecContext(writeCtx, `UPDATE ai_run_steps SET status='completed' WHERE status='waiting' AND run_id IN (SELECT id FROM ai_runs WHERE user_id=? AND conversation_id=? AND status=? AND id<>?)`, meta.UserID, meta.ConversationID, RunWaiting, meta.RunID)
		_, _ = s.db.ExecContext(writeCtx, `UPDATE ai_runs SET status=?, waiting=0, updated_at=?, finished_at=? WHERE user_id=? AND conversation_id=? AND status=? AND id<>?`, RunDone, now, now, meta.UserID, meta.ConversationID, RunWaiting, meta.RunID)
	}
}

// panelNote reports whether a user row was written by the panel or the
// client for the model (card results, scope changes, waiting-list notes).
func panelNote(content string) bool {
	for _, prefix := range []string{"[操作结果]", clientResultsPrefix, "[scope-change]", "（用户在「待我确认」", "（这项修改等待确认"} {
		if strings.HasPrefix(content, prefix) {
			return true
		}
	}
	return false
}

func (s *Service) setRunStatus(ctx context.Context, id, status, failure string, finished bool) {
	if !s.runsStored() {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	now := formatTime(time.Now())
	finishedAt := ""
	if finished {
		finishedAt = now
	}
	if failure != "" {
		_, _ = s.db.ExecContext(writeCtx, `UPDATE ai_runs SET status=?, error=?, updated_at=?, finished_at=? WHERE id=?`, status, failure, now, finishedAt, id)
		return
	}
	_, _ = s.db.ExecContext(writeCtx, `UPDATE ai_runs SET status=?, updated_at=?, finished_at=? WHERE id=?`, status, now, finishedAt, id)
}

const runColumns = `id,user_id,role,conversation_id,host_id,kind,title,status,steps,waiting,todo,tokens,error,request,started_at,updated_at,finished_at`

func scanRun(scanner interface{ Scan(...any) error }) (RunRecord, error) {
	var record RunRecord
	var todo, started, updated, finished string
	if err := scanner.Scan(&record.ID, &record.UserID, &record.Role, &record.ConversationID, &record.HostID, &record.Kind, &record.Title, &record.Status, &record.Steps, &record.Waiting, &todo, &record.Tokens, &record.Error, &record.request, &started, &updated, &finished); err != nil {
		return RunRecord{}, err
	}
	if strings.TrimSpace(todo) != "" {
		record.Todo = json.RawMessage(todo)
	}
	record.StartedAt, record.UpdatedAt = parseTime(started), parseTime(updated)
	if finished != "" {
		at := parseTime(finished)
		record.FinishedAt = &at
	}
	return record, nil
}

// StoredRun reads one of the user's runs and its steps.
func (s *Service) StoredRun(ctx context.Context, userID, runID string) (RunRecord, []RunStep, error) {
	if !s.runsStored() {
		return RunRecord{}, nil, ErrRunNotFound
	}
	record, err := scanRun(s.db.QueryRowContext(ctx, `SELECT `+runColumns+` FROM ai_runs WHERE id=?`, strings.TrimSpace(runID)))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && record.UserID != userID) {
		return RunRecord{}, nil, ErrRunNotFound
	}
	if err != nil {
		return RunRecord{}, nil, err
	}
	record.Live = s.liveRun(record.ID)
	steps, err := s.runSteps(ctx, record.ID)
	return record, steps, err
}

func (s *Service) runSteps(ctx context.Context, runID string) ([]RunStep, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq,tool,status,mutating,verified,risk,summary,started_at,duration_ms FROM ai_run_steps WHERE run_id=? ORDER BY seq`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	steps := []RunStep{}
	for rows.Next() {
		var step RunStep
		var mutating int
		var started string
		if err := rows.Scan(&step.Seq, &step.Tool, &step.Status, &mutating, &step.Verified, &step.Risk, &step.Summary, &started, &step.DurationMS); err != nil {
			return nil, err
		}
		step.Mutating, step.StartedAt = mutating == 1, parseTime(started)
		steps = append(steps, step)
	}
	return steps, rows.Err()
}

// RunHistory lists the user's recent runs, newest first.
func (s *Service) RunHistory(ctx context.Context, userID string, limit int) ([]RunRecord, error) {
	if !s.runsStored() {
		return []RunRecord{}, nil
	}
	if limit <= 0 || limit > runHistoryLimit {
		limit = runHistoryLimit
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+runColumns+` FROM ai_runs WHERE user_id=? ORDER BY started_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []RunRecord{}
	for rows.Next() {
		record, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		record.Live = s.liveRun(record.ID)
		records = append(records, record)
	}
	return records, rows.Err()
}

func (s *Service) liveRun(id string) bool {
	s.runs.mu.Lock()
	defer s.runs.mu.Unlock()
	run, ok := s.runs.items[id]
	if !ok {
		return false
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	return !run.done
}

// storedFrames reads a run's events.
func (s *Service) storedFrames(ctx context.Context, runID string) ([]runFrame, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq,frame FROM ai_run_events WHERE run_id=? ORDER BY seq`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	frames := []runFrame{}
	for rows.Next() {
		var frame runFrame
		var data string
		if err := rows.Scan(&frame.seq, &data); err != nil {
			return nil, err
		}
		frame.data = []byte(data)
		frames = append(frames, frame)
	}
	return frames, rows.Err()
}

// replayRun builds a finished run from storage, so a viewer can read it
// after the run left memory or the panel restarted.
func (s *Service) replayRun(ctx context.Context, userID, runID string) (*Run, error) {
	record, _, err := s.StoredRun(ctx, userID, runID)
	if err != nil {
		return nil, err
	}
	frames, err := s.storedFrames(ctx, record.ID)
	if err != nil {
		return nil, err
	}
	run := &Run{storedReplay: true, id: record.ID, userID: record.UserID, conversationID: record.ConversationID, startedAt: record.StartedAt, cancel: func() {}, changed: make(chan struct{}), done: record.Status != RunRunning, finishedAt: time.Now()}
	for _, frame := range frames {
		run.append(frame)
		if frame.seq > run.last {
			run.last = frame.seq
		}
	}
	if !run.done {
		// Stored as running but not in memory: the panel is still recovering
		// it; show what there is and end.
		run.done = true
	}
	return run, nil
}

// RecoverRuns runs once at startup. Runs that were running when the panel
// stopped become interrupted (to continue by themselves) or attention (a
// change was executing; a person checks first). It returns the interrupted
// ones for the caller to continue.
func (s *Service) RecoverRuns(ctx context.Context) ([]RunRecord, []RunRecord, error) {
	if !s.runsStored() {
		return nil, nil, nil
	}
	cutoff := formatTime(time.Now().AddDate(0, 0, -runKeepDays))
	_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_run_checkpoints WHERE run_id IN (SELECT id FROM ai_runs WHERE started_at < ?)`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_run_events WHERE run_id IN (SELECT id FROM ai_runs WHERE started_at < ?)`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_run_steps WHERE run_id IN (SELECT id FROM ai_runs WHERE started_at < ?)`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_runs WHERE started_at < ?`, cutoff)
	rows, err := s.db.QueryContext(ctx, `SELECT `+runColumns+` FROM ai_runs WHERE status=?`, RunRunning)
	if err != nil {
		return nil, nil, err
	}
	records := []RunRecord{}
	for rows.Next() {
		record, err := scanRun(rows)
		if err != nil {
			rows.Close()
			return nil, nil, err
		}
		records = append(records, record)
	}
	rows.Close()
	var resume, attention []RunRecord
	for _, record := range records {
		if s.liveRun(record.ID) {
			continue
		}
		steps, err := s.runSteps(ctx, record.ID)
		if err != nil {
			continue
		}
		if interruptedChange(steps) {
			s.setRunStatus(ctx, record.ID, RunAttention, "面板在一次修改执行期间重启，修改是否完成未知，需要人工确认", true)
			record.Status = RunAttention
			attention = append(attention, record)
			continue
		}
		if record.request == "" {
			s.setRunStatus(ctx, record.ID, RunFailed, "面板重启后无法继续这次运行", true)
			continue
		}
		s.setRunStatus(ctx, record.ID, RunInterrupted, "", false)
		record.Status = RunInterrupted
		resume = append(resume, record)
	}
	return resume, attention, nil
}

// interruptedChange is true when a step that changes something had started
// and not finished.
func interruptedChange(steps []RunStep) bool {
	for _, step := range steps {
		if step.Status == "running" && step.Mutating {
			return true
		}
	}
	return false
}

// ResumeRequest rebuilds the request of a stored run with a note telling the
// model what already happened, so it continues instead of starting over.
func (s *Service) ResumeRequest(ctx context.Context, userID, runID string) (RunRecord, ChatRequest, error) {
	record, steps, err := s.StoredRun(ctx, userID, runID)
	if err != nil {
		return RunRecord{}, ChatRequest{}, err
	}
	if record.Live {
		return RunRecord{}, ChatRequest{}, ErrRunBusy
	}
	switch record.Status {
	case RunInterrupted, RunPaused, RunAttention, RunFailed:
	default:
		return RunRecord{}, ChatRequest{}, ErrRunNotResumable
	}
	var request ChatRequest
	if record.request == "" || json.Unmarshal([]byte(record.request), &request) != nil {
		return RunRecord{}, ChatRequest{}, ErrRunNotResumable
	}
	request.RequestID = record.ID
	if s.requestActive(record.ID) {
		// Something still holds the old id (a client tool's answer or a
		// browser retry): continue as a new run of the same conversation
		// instead of failing at once as a duplicate.
		request.RequestID = uuid.NewString()
	}
	note := resumeNote(record, steps)
	if checkpoint, ok := s.latestCheckpoint(ctx, userID, runID); ok {
		note += checkpointNote(checkpoint)
	}
	request.Messages = append(request.Messages, ChatMessage{Role: "user", Content: note})
	return record, request, nil
}

func resumeNote(record RunRecord, steps []RunStep) string {
	var builder strings.Builder
	switch record.Status {
	case RunPaused:
		builder.WriteString("[继续运行] 用户暂停后要求继续这次任务。")
	case RunAttention:
		builder.WriteString("[继续运行] 面板在一次修改执行期间重启，那次修改是否完成未知。先用只读工具确认当前状态，不要直接重复那次修改。")
	default:
		builder.WriteString("[继续运行] 面板在这次任务进行中重启，现在从中断处继续。")
	}
	if len(steps) > 0 {
		builder.WriteString("\n已经做过的步骤：")
		for _, step := range steps {
			fmt.Fprintf(&builder, "\n- %s：%s", step.Tool, map[string]string{"completed": "完成", "failed": "失败", "waiting": "等待确认", "running": "执行中被打断"}[step.Status])
			if step.Summary != "" {
				builder.WriteString("（" + step.Summary + "）")
			}
		}
	}
	builder.WriteString("\n不要重复已经成功的修改；需要时先检查现状，再完成剩下的部分并总结。")
	return builder.String()
}

// CurrentRole is the user's role now, or an error when the account is gone
// or disabled; continuing a run in the background acts as that user.
func (s *Service) CurrentRole(ctx context.Context, userID string) (string, error) {
	if s == nil || s.cfg.ResolveUser == nil {
		return "", ErrUnavailable
	}
	return s.cfg.ResolveUser(ctx, userID)
}

// closeAnsweredRuns ends the waiting runs of a conversation once none of its
// cards is still open (AI-02), the same as answering them in a new turn.
func (s *Service) closeAnsweredRuns(userID, conversationID string) {
	if conversationID == "" || !s.runsStored() {
		return
	}
	s.actions.mu.Lock()
	for _, item := range s.actions.items {
		if item.userID == userID && item.conversationID == conversationID && time.Now().Before(item.expires) {
			s.actions.mu.Unlock()
			return
		}
	}
	s.actions.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if s.extensions() {
		var open int
		if s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_waiting_actions WHERE user_id=? AND conversation_id=? AND expires_at>?`, userID, conversationID, formatTime(time.Now())).Scan(&open) == nil && open > 0 {
			return
		}
	}
	now := formatTime(time.Now())
	_, _ = s.db.ExecContext(ctx, `UPDATE ai_run_steps SET status='completed' WHERE status='waiting' AND run_id IN (SELECT id FROM ai_runs WHERE user_id=? AND conversation_id=? AND status=?)`, userID, conversationID, RunWaiting)
	_, _ = s.db.ExecContext(ctx, `UPDATE ai_runs SET status=?, waiting=0, updated_at=?, finished_at=? WHERE user_id=? AND conversation_id=? AND status=?`, RunDone, now, now, userID, conversationID, RunWaiting)
}
