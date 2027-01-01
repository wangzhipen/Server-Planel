package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// ErrRunsUnsupported means the engine runs turns inside the request instead.
var ErrRunsUnsupported = errors.New("AI runs are not supported by this engine")

// RunEngine runs assistant turns on the panel, apart from any connection.
type RunEngine interface {
	StartRun(ctx context.Context, userID, runID, conversationID string, failure func(error) []byte, work func(context.Context, io.Writer) error) (*core.Run, error)
	StartRecordedRun(ctx context.Context, meta core.RunMeta, resume bool, failure func(error) []byte, work func(context.Context, io.Writer) error) (*core.Run, error)
	PauseRun(userID, runID string) error
	WakeProviderPause(userID, runID string) (bool, error)
	StoredRun(ctx context.Context, userID, runID string) (core.RunRecord, []core.RunStep, error)
	RunHistory(ctx context.Context, userID string, limit int) ([]core.RunRecord, error)
	ResumeRequest(ctx context.Context, userID, runID string) (core.RunRecord, core.ChatRequest, error)
	RecoverRuns(ctx context.Context) ([]core.RunRecord, []core.RunRecord, error)
	CurrentRole(ctx context.Context, userID string) (string, error)
	FindRun(userID, runID string) (*core.Run, error)
	CancelRun(userID, runID string) error
	Interject(userID, runID, content string, urgent bool, mode string) (core.Interjection, error)
	Interjections(userID, runID string) ([]core.Interjection, error)
	WithdrawInterjection(userID, runID, id string) error
	ActiveRuns(userID, conversationID string) []core.RunView
	ConfirmMCPAction(ctx context.Context, userID, role, hostID, tool, token string) (any, error)
	RunLocalTool(ctx context.Context, userID, role, hostID, name string, arguments map[string]any) (any, error)
	AppendNote(ctx context.Context, userID, conversationID, hostID, content string) error
	ClientResults(userID, conversationID string, results []core.ClientToolResult) (string, []string, int)
	SaveReport(ctx context.Context, report core.Report) (core.Report, error)
	Changes(ctx context.Context, userID, hostID string, limit int) ([]core.ChangeRecord, error)
	UndoChangeByID(ctx context.Context, userID, role, id string) (core.ChangeRecord, any, error)
	Change(ctx context.Context, userID, id string) (core.ChangeRecord, error)
}

func (s *Service) runEngine() (RunEngine, error) {
	if s == nil || s.engine == nil {
		return nil, core.ErrUnavailable
	}
	engine, ok := s.engine.(RunEngine)
	if !ok {
		return nil, ErrRunsUnsupported
	}
	return engine, nil
}

const actionNotePrefix = "[操作结果] "

// StartChat starts a turn, or attaches to the one already using this id. When
// the request approves a card, the approved action runs first and the turn
// continues with its result, so the browser only has to watch.
func (s *Service) StartChat(ctx context.Context, actor hosts.User, input core.ChatRequest, failure func(error) []byte) (*core.Run, error) {
	engine, err := s.runEngine()
	if err != nil {
		return nil, err
	}
	if err := s.authorizeHost(actor, input.HostID); err != nil {
		return nil, err
	}
	input.Page = s.checkedPage(actor, input.Page)
	return s.startChat(ctx, engine, actor, input, false, failure)
}

// checkedPage keeps the page context only for a host the user can reach: a
// page on another host loses its host and the object on it.
func (s *Service) checkedPage(actor hosts.User, page *core.PageContext) *core.PageContext {
	page = page.Clean()
	if page == nil || page.HostID == "" {
		return page
	}
	if err := s.authorizeHost(actor, page.HostID); err != nil {
		page.HostID, page.Object = "", nil
		return page.Clean()
	}
	return page
}

// startChat runs one turn as a recorded run; with resume it continues a
// stored run under the same id.
func (s *Service) startChat(ctx context.Context, engine RunEngine, actor hosts.User, input core.ChatRequest, resume bool, failure func(error) []byte) (*core.Run, error) {
	input.UserID, input.UserRole = actor.ID, actor.Role
	input.OnAutoAction = func(tool, hostID, summary string, runErr error) {
		outcome := "success"
		if runErr != nil {
			outcome = "failed"
		}
		audit.RecordBestEffort(context.WithoutCancel(ctx), s.audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "ai.action.auto", HostID: hostID, Target: tool, Outcome: outcome, Message: truncateSummary(summary)})
	}
	recorded := input
	meta := core.RunMeta{RunID: input.RequestID, UserID: actor.ID, Role: actor.Role, ConversationID: input.ConversationID, HostID: input.HostID, Kind: "chat", Request: &recorded}
	return engine.StartRecordedRun(ctx, meta, resume, failure, func(runCtx context.Context, output io.Writer) error {
		if len(input.ConfirmActions) > 0 {
			proceed, err := s.runConfirmed(runCtx, engine, actor, &input, output)
			if err != nil || !proceed {
				return err
			}
		}
		if len(input.ClientResults) > 0 {
			if proceed, err := runClientResults(engine, actor, &input, output); err != nil || !proceed {
				return err
			}
		}
		return s.engine.Stream(runCtx, actor.ID, input, output)
	})
}

// runClientResults puts what the user's client sent back (plan CA2) on the
// end of the conversation for the model. Only cards this user's turn issued
// in this conversation count, each once.
func runClientResults(engine RunEngine, actor hosts.User, input *core.ChatRequest, output io.Writer) (bool, error) {
	results := input.ClientResults
	input.ClientResults = nil
	message, images, accepted := engine.ClientResults(actor.ID, input.ConversationID, results)
	if err := writeRunEvent(output, map[string]any{"type": "client_results", "accepted": accepted, "sent": len(results)}); err != nil {
		return false, err
	}
	if message == "" {
		_ = writeRunEvent(output, map[string]any{"type": "done"})
		return false, nil
	}
	input.Messages = append(input.Messages, core.ChatMessage{Role: "user", Content: message})
	input.Images = images
	return true, nil
}

func truncateSummary(summary string) string {
	if len(summary) > 240 {
		return summary[:240]
	}
	return summary
}

// runConfirmed executes the approved actions and puts their results on the end
// of the conversation for the model. It returns false when there is nothing for
// the model to continue with.
func (s *Service) runConfirmed(ctx context.Context, engine RunEngine, actor hosts.User, input *core.ChatRequest, output io.Writer) (bool, error) {
	confirms := input.ConfirmActions
	input.ConfirmActions = nil
	blocks, failed := []string{}, false
	for _, confirm := range confirms {
		if ctx.Err() != nil {
			break
		}
		if err := writeRunEvent(output, map[string]any{"type": "action_started", "token": confirm.Token}); err != nil {
			return false, err
		}
		status, value, failure, change := s.runOneConfirmed(ctx, engine, actor, confirm, input.HostID)
		event := map[string]any{"type": "action_result", "token": confirm.Token, "status": status, "result": value}
		if len(change) > 0 {
			event["change"] = change
		}
		if failure != "" {
			event["error"] = failure
		}
		if err := writeRunEvent(output, event); err != nil {
			return false, err
		}
		switch status {
		case "success":
			blocks = append(blocks, fmt.Sprintf("%s%s\n执行成功。输出：\n```\n%s\n```%s", actionNotePrefix, confirm.NoteOK, boundedResultText(value), changeNote(change)))
		case "failed":
			failed = true
			block := fmt.Sprintf("%s%s\n执行失败。错误：%s", actionNotePrefix, confirm.NoteFailed, failure)
			if receipt, ok := value.(map[string]any); ok && receipt["steps"] != nil {
				block += "\n已执行和跳过的步骤如下，请核对状态，勿重放已执行的变更。\n```\n" + boundedResultText(value) + "\n```"
			}
			blocks = append(blocks, block)
		}
	}
	if err := ctx.Err(); err != nil {
		content := strings.Join(append(blocks, "用户中止了执行。"), "\n\n")
		_ = engine.AppendNote(ctx, actor.ID, input.ConversationID, firstText(input.HostID, confirms[0].HostID), content)
		return false, err
	}
	if len(blocks) == 0 {
		// Every card had already run or expired: the cards just need to say so.
		_ = writeRunEvent(output, map[string]any{"type": "done"})
		return false, nil
	}
	if input.HostID == "" && len(confirms) == 1 {
		input.HostID = confirms[0].HostID
	}
	ending := "基于结果继续原来的任务。"
	if failed {
		ending = "说明失败原因并给出可行的替代办法，不要原样重试。"
	}
	input.Messages = append(input.Messages, core.ChatMessage{Role: "user", Content: strings.Join(blocks, "\n\n") + "\n\n" + ending})
	return true, nil
}

// runOneConfirmed runs one approved card: success, failed, or expired when it
// already ran, ran out of time or is not this user's.
func (s *Service) runOneConfirmed(ctx context.Context, engine RunEngine, actor hosts.User, confirm core.ChatConfirm, hostID string) (string, any, string, map[string]any) {
	if confirm.Source == "" || confirm.Source == "ai" {
		result, err := s.ConfirmAction(ctx, actor, confirm.Token)
		if err != nil {
			if errors.Is(err, core.ErrActionNotFound) || errors.Is(err, core.ErrActionDenied) {
				return "expired", nil, "", nil
			}
			return "failed", nil, err.Error(), nil
		}
		if result["status"] != "success" {
			failure, _ := result["error"].(string)
			return "failed", result["result"], failure, nil
		}
		change := map[string]any{}
		for _, key := range []string{"changeId", "verified", "verification", "undo", "hint"} {
			if value, ok := result[key]; ok {
				change[key] = value
			}
		}
		return "success", result["result"], "", change
	}
	result, err := engine.ConfirmMCPAction(ctx, actor.ID, actor.Role, firstText(confirm.HostID, hostID), confirm.Tool, confirm.Token)
	if err != nil {
		return "failed", nil, err.Error(), nil
	}
	return "success", result, "", nil
}

// changeNote tells the model what the check after a confirmed change found
// and whether it can be undone, so its answer says so.
func changeNote(change map[string]any) string {
	if len(change) == 0 {
		return ""
	}
	lines := []string{}
	if verified, ok := change["verified"].(bool); ok {
		state := "通过"
		if !verified {
			state = "没有通过"
		}
		detail, _ := change["verification"].(string)
		lines = append(lines, strings.TrimSpace("改动后的检查："+state+" "+detail))
	}
	if undo, ok := change["undo"].(map[string]any); ok {
		if undo["available"] == true {
			summary, _ := undo["summary"].(string)
			id, _ := change["changeId"].(string)
			lines = append(lines, "用户可以在卡片上一键撤销（"+strings.NewReplacer("（", "(", "）", ")").Replace(summary)+"）。变更编号："+id)
		} else if reason, _ := undo["reason"].(string); reason != "" {
			lines = append(lines, "这次修改不能一键撤销："+reason)
		}
	}
	if hint, _ := change["hint"].(string); hint != "" {
		lines = append(lines, hint)
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n" + strings.Join(lines, "\n")
}

func firstText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func boundedResultText(value any) string {
	// Keep retry metadata off the LLM prompt summary so the model sees concise
	// step outcomes without duplicating every skipped step's full payload.
	if m, ok := value.(map[string]any); ok && m["remaining"] != nil {
		trimmed := make(map[string]any, len(m))
		for k, v := range m {
			if k != "remaining" {
				trimmed[k] = v
			}
		}
		value = trimmed
	}
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return ""
	}
	if len(encoded) > 6000 {
		// A long result should not hide the outcome of later steps. Keep
		// identifiers and states, omitting verbose per-step output first.
		var batch struct {
			Steps []map[string]any `json:"steps"`
		}
		if json.Unmarshal(encoded, &batch) == nil && len(batch.Steps) > 0 && len(batch.Steps) <= 20 {
			for _, step := range batch.Steps {
				for k := range step {
					switch k {
					case "step", "tool", "operation", "hostId", "status", "risk", "verified", "changeId", "pending", "taskId":
					default:
						delete(step, k)
					}
				}
			}
			if compact, err := json.Marshal(batch); err == nil && len(compact) <= 6000 {
				return string(compact)
			}
		}
		return strings.ToValidUTF8(string(encoded[:6000]), "") + "\n…（输出已截断）"
	}
	return string(encoded)
}

func writeRunEvent(output io.Writer, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = output.Write([]byte("data: " + string(encoded) + "\n\n"))
	return err
}

// FindRun returns the actor's run.
func (s *Service) FindRun(actor hosts.User, runID string) (*core.Run, error) {
	engine, err := s.runEngine()
	if err != nil {
		return nil, err
	}
	return engine.FindRun(actor.ID, runID)
}

// CancelRun stops the actor's run and the tool it is waiting on.
func (s *Service) CancelRun(actor hosts.User, runID string) error {
	engine, err := s.runEngine()
	if err != nil {
		return err
	}
	return engine.CancelRun(actor.ID, runID)
}

// ActiveRuns lists the actor's unfinished runs.
func (s *Service) ActiveRuns(actor hosts.User, conversationID string) ([]core.RunView, error) {
	engine, err := s.runEngine()
	if err != nil {
		return nil, err
	}
	return engine.ActiveRuns(actor.ID, conversationID), nil
}

// RecordDeclined keeps a declined card in the conversation, so the model does
// not treat it as still waiting.
func (s *Service) RecordDeclined(ctx context.Context, actor hosts.User, conversationID, hostID, note string) error {
	engine, err := s.runEngine()
	if err != nil || strings.TrimSpace(note) == "" {
		return nil
	}
	return engine.AppendNote(ctx, actor.ID, conversationID, hostID, actionNotePrefix+note+"\n用户拒绝了这个操作，没有执行。不要再次提出。")
}

// RecordUndone keeps an undo in the conversation, so the model knows the file
// is back to what it was.
func (s *Service) RecordUndone(ctx context.Context, actor hosts.User, conversationID, hostID, note string) error {
	engine, err := s.runEngine()
	if err != nil || strings.TrimSpace(note) == "" {
		return nil
	}
	return engine.AppendNote(ctx, actor.ID, conversationID, hostID, actionNotePrefix+note+"\n用户撤销了这次修改，文件已恢复。")
}

// UndoChange restores a file the assistant changed. Only server-recorded
// changes owned by the actor on an authorized host can be undone.
func (s *Service) UndoChange(ctx context.Context, actor hosts.User, hostID string, arguments map[string]any) (any, error) {
	engine, err := s.runEngine()
	if err != nil {
		return nil, err
	}
	remove, _ := arguments["remove"].(bool)
	need := hosts.LevelOperate
	if remove {
		need = hosts.LevelManage
	}
	if err := s.authorizeHostLevel(actor, hostID, need); err != nil {
		return nil, err
	}
	wantPath, _ := arguments["path"].(string)
	wantPath = strings.TrimSpace(wantPath)
	wantBackup, _ := arguments["backup"].(string)
	wantBackup = strings.TrimSpace(wantBackup)
	finder, ok := engine.(interface {
		FindUndoableConfigRestore(ctx context.Context, userID, hostID, targetPath, backup string, remove bool) (string, error)
	})
	if !ok {
		return nil, core.ErrChangeNotFound
	}
	changeID, err := finder.FindUndoableConfigRestore(ctx, actor.ID, hostID, wantPath, wantBackup, remove)
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	_, value, runErr := engine.UndoChangeByID(runCtx, actor.ID, actor.Role, changeID)
	outcome := "success"
	if runErr != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "ai.action.undo", HostID: hostID, Target: wantPath, Outcome: outcome})
	return value, runErr
}

// Interject puts a message into the actor's running turn (DA7.5).
func (s *Service) Interject(actor hosts.User, runID, content string, urgent bool, mode string) (core.Interjection, error) {
	engine, err := s.runEngine()
	if err != nil {
		return core.Interjection{}, err
	}
	return engine.Interject(actor.ID, runID, content, urgent, mode)
}

// Interjections lists what the actor's running turn has not read yet.
func (s *Service) Interjections(actor hosts.User, runID string) ([]core.Interjection, error) {
	engine, err := s.runEngine()
	if err != nil {
		return nil, err
	}
	return engine.Interjections(actor.ID, runID)
}

// WithdrawInterjection takes back an interjection not read yet.
func (s *Service) WithdrawInterjection(actor hosts.User, runID, id string) error {
	engine, err := s.runEngine()
	if err != nil {
		return err
	}
	return engine.WithdrawInterjection(actor.ID, runID, id)
}
