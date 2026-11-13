package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
)

// Waiting changes (plan A2): every change the assistant proposes waits for
// the user who asked for it, in the conversation and in the "waiting for me"
// list of the inbox. One that waits longer than a few minutes is announced
// once on the notification channels with a link to the panel, never with an
// approve link: approving happens only in a signed-in session. After a day
// it is cancelled, the cancellation is recorded, and it can no longer run.

// confirmNotifyAfter is how long a change waits before it is announced; the
// sweep runs every minute, so the message leaves within five minutes.
const confirmNotifyAfter = 3 * time.Minute

// WaitingAction is one change waiting for its user.
type WaitingAction struct {
	ID             string         `json:"id"`
	Tool           string         `json:"tool"`
	HostID         string         `json:"hostId"`
	Summary        string         `json:"summary"`
	Risk           string         `json:"risk"`
	Undo           map[string]any `json:"undo,omitempty"`
	ConversationID string         `json:"conversationId,omitempty"`
	CreatedAt      time.Time      `json:"createdAt"`
	ExpiresAt      time.Time      `json:"expiresAt"`
}

// ConfirmationHooks reach outside the AI package: the notification
// channels and the audit log.
type ConfirmationHooks struct {
	// Notify announces a waiting change to the user's notification
	// channels. link is the panel path of the waiting list.
	Notify func(userID, title, text, link string)
	// Record writes one audit entry (action is "ai.action.expired").
	Record func(ctx context.Context, userID, action, hostID, target, message string)
}

// ErrWaitingL3 refuses to approve a destructive change from the list without
// the second confirmation the conversation card asks for too.
var ErrWaitingL3 = errorText("this change is high risk: confirm it a second time")

// SetConfirmationHooks attaches the notification and audit hooks.
func (s *Service) SetConfirmationHooks(hooks ConfirmationHooks) {
	if s != nil {
		s.confirmHooks = hooks
	}
}

// Waiting lists the user's changes that still wait, oldest first.
func (s *Service) Waiting(ctx context.Context, userID string) ([]WaitingAction, error) {
	out := []WaitingAction{}
	if s == nil || strings.TrimSpace(userID) == "" {
		return out, nil
	}
	now := time.Now()
	if !s.extensions() {
		for _, item := range s.actions.list(userID, now) {
			out = append(out, waitingView(item))
		}
		sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,tool,host_id,summary,risk,undo,conversation_id,created_at,expires_at FROM ai_waiting_actions WHERE user_id=? AND expires_at>=? ORDER BY created_at LIMIT 200`, userID, formatTime(now))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item WaitingAction
		var undo, created, expires string
		if err := rows.Scan(&item.ID, &item.Tool, &item.HostID, &item.Summary, &item.Risk, &undo, &item.ConversationID, &created, &expires); err != nil {
			return out, err
		}
		_ = json.Unmarshal([]byte(undo), &item.Undo)
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		item.ExpiresAt, _ = time.Parse(time.RFC3339Nano, expires)
		out = append(out, item)
	}
	return out, rows.Err()
}

func waitingView(item pendingAction) WaitingAction {
	return WaitingAction{ID: item.id, Tool: item.tool.Name, HostID: item.hostID, Summary: item.summary, Risk: item.risk, ConversationID: item.conversationID, CreatedAt: item.created.UTC(), ExpiresAt: item.expires.UTC(), Undo: undoPreview(item.tool, LocalCall{UserID: item.userID, Role: item.role, HostID: item.hostID, Arguments: item.arguments})}
}

// ConfirmWaiting runs one waiting change from the list. The user is the one
// signed in; an L3 change needs highRisk, the list's second confirmation.
// The conversation it came from is told, so the assistant knows.
func (s *Service) ConfirmWaiting(ctx context.Context, userID, role, id string, highRisk bool) (map[string]any, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrActionNotFound
	}
	if !highRisk {
		risk, err := s.waitingRisk(ctx, userID, id)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(risk, "L3") {
			return nil, ErrWaitingL3
		}
	}
	var action pendingAction
	var err error
	if s.extensions() {
		action, err = s.claimAction(ctx, "id", id, userID, role)
	} else {
		var found bool
		action, found, err = s.actions.takeID(id, userID)
		if !found && err == nil {
			err = ErrActionNotFound
		}
	}
	if err != nil {
		return nil, err
	}
	result, err := s.runAction(ctx, action, userID, role)
	stepStatus := "completed"
	if err != nil || result["status"] != "success" {
		stepStatus = "failed"
	}
	s.settleWaitingRun(ctx, userID, action.conversationID, action.tool.Name, stepStatus)
	if err == nil {
		outcome := "已执行"
		if result["status"] != "success" {
			outcome = fmt.Sprintf("执行失败：%v", result["error"])
		}
		s.noteConversation(ctx, userID, action.conversationID, action.hostID, fmt.Sprintf("（用户在「待我确认」里批准了：%s。%s）", action.summary, outcome))
	}
	return result, err
}

// RejectWaiting cancels one waiting change from the list.
func (s *Service) RejectWaiting(ctx context.Context, userID, id string) error {
	if s == nil {
		return ErrUnavailable
	}
	id = strings.TrimSpace(id)
	if !s.extensions() {
		action, found, err := s.actions.takeID(id, userID)
		if err != nil {
			return err
		}
		if !found {
			return ErrActionNotFound
		}
		s.settleWaitingRun(ctx, userID, action.conversationID, action.tool.Name, "cancelled")
		s.noteConversation(ctx, userID, action.conversationID, action.hostID, "（用户在「待我确认」里拒绝了："+action.summary+"）")
		return nil
	}
	var owner, conversationID, hostID, summary, tool string
	err := s.db.QueryRowContext(ctx, `DELETE FROM ai_waiting_actions WHERE id=? AND user_id=? RETURNING user_id,conversation_id,host_id,summary,tool`, id, userID).Scan(&owner, &conversationID, &hostID, &summary, &tool)
	if err != nil {
		var other string
		if s.db.QueryRowContext(ctx, `SELECT user_id FROM ai_waiting_actions WHERE id=?`, id).Scan(&other) == nil && other != userID {
			return ErrActionDenied
		}
		return ErrActionNotFound
	}
	s.settleWaitingRun(ctx, userID, conversationID, tool, "cancelled")
	s.noteConversation(ctx, userID, conversationID, hostID, "（用户在「待我确认」里拒绝了："+summary+"）")
	return nil
}

func (s *Service) waitingRisk(ctx context.Context, userID, id string) (string, error) {
	if !s.extensions() {
		item, ok := s.actions.peekID(id, userID)
		if !ok {
			return "", ErrActionNotFound
		}
		return item.risk, nil
	}
	var owner, risk string
	if err := s.db.QueryRowContext(ctx, `SELECT user_id,risk FROM ai_waiting_actions WHERE id=?`, id).Scan(&owner, &risk); err != nil {
		return "", ErrActionNotFound
	}
	if owner != userID {
		return "", ErrActionDenied
	}
	return risk, nil
}

func (s *Service) noteConversation(ctx context.Context, userID, conversationID, hostID, text string) {
	if conversationID == "" {
		return
	}
	if err := s.AppendNote(ctx, userID, conversationID, hostID, text); err != nil && !errors.Is(err, ErrNotFound) {
		log.Printf("AI waiting change note: %v", err)
	}
}

type expiredAction struct {
	id, userID, hostID, tool, summary, conversationID string
}

// recordExpired writes the audit entry and the conversation note for
// changes cancelled because nobody answered in time.
func (s *Service) recordExpired(ctx context.Context, items []expiredAction) {
	for _, item := range items {
		if s.confirmHooks.Record != nil {
			s.confirmHooks.Record(ctx, item.userID, "ai.action.expired", item.hostID, item.tool, "AI change expired unconfirmed and was cancelled: "+item.summary)
		}
		s.settleWaitingRun(ctx, item.userID, item.conversationID, item.tool, "cancelled")
		s.noteConversation(ctx, item.userID, item.conversationID, item.hostID, "（这项修改等待确认超过 24 小时，已自动取消，没有执行："+item.summary+"）")
	}
}

// SweepWaiting cancels expired changes and announces the ones waiting
// longer than confirmNotifyAfter. It returns how many of each.
func (s *Service) SweepWaiting(ctx context.Context, now time.Time) (expired, announced int) {
	if s == nil {
		return 0, 0
	}
	if !s.extensions() {
		for _, item := range s.actions.expire(now) {
			s.recordExpired(ctx, []expiredAction{{id: item.id, userID: item.userID, hostID: item.hostID, tool: item.tool.Name, summary: item.summary, conversationID: item.conversationID}})
			expired++
		}
		return expired, 0
	}
	rows, err := s.db.QueryContext(ctx, `DELETE FROM ai_waiting_actions WHERE expires_at<? RETURNING id,user_id,host_id,tool,summary,conversation_id`, formatTime(now))
	if err == nil {
		items := []expiredAction{}
		for rows.Next() {
			var item expiredAction
			if rows.Scan(&item.id, &item.userID, &item.hostID, &item.tool, &item.summary, &item.conversationID) == nil {
				items = append(items, item)
			}
		}
		rows.Close()
		s.recordExpired(ctx, items)
		expired = len(items)
	}
	if s.confirmHooks.Notify == nil {
		return expired, 0
	}
	type due struct{ id, userID, hostID, tool, summary, risk string }
	pending := []due{}
	rows, err = s.db.QueryContext(ctx, `SELECT id,user_id,host_id,tool,summary,risk FROM ai_waiting_actions WHERE notified_at='' AND created_at<? ORDER BY created_at LIMIT 50`, formatTime(now.Add(-confirmNotifyAfter)))
	if err != nil {
		return expired, 0
	}
	for rows.Next() {
		var item due
		if rows.Scan(&item.id, &item.userID, &item.hostID, &item.tool, &item.summary, &item.risk) == nil {
			pending = append(pending, item)
		}
	}
	rows.Close()
	for _, item := range pending {
		// Claim before sending, so two panels or two sweeps announce once.
		result, err := s.db.ExecContext(ctx, `UPDATE ai_waiting_actions SET notified_at=? WHERE id=? AND notified_at=''`, formatTime(now), item.id)
		if err != nil {
			continue
		}
		if changed, _ := result.RowsAffected(); changed != 1 {
			continue
		}
		title := "AI 修改等你确认 / An AI change needs your confirmation"
		text := fmt.Sprintf("%s\n风险 %s · %s\n请回到面板确认或拒绝；这条消息里没有批准链接。24 小时内不处理会自动取消。\nOpen the panel to confirm or decline; this message cannot approve it.", clipRunes(strings.TrimSpace(item.summary), 300), item.risk, item.tool)
		s.confirmHooks.Notify(item.userID, title, text, "/ai?waiting="+item.id)
		announced++
	}
	return expired, announced
}

// StartConfirmationSweeper runs SweepWaiting every minute until ctx ends.
func (s *Service) StartConfirmationSweeper(ctx context.Context) {
	if s == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				sweepCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				s.SweepWaiting(sweepCtx, now)
				cancel()
			}
		}
	}()
}

// Memory-store helpers for panels without the extension tables.

func (s *actionStore) list(userID string, now time.Time) []pendingAction {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []pendingAction{}
	for _, item := range s.items {
		if item.userID == userID && !now.After(item.expires) {
			out = append(out, item)
		}
	}
	return out
}

func (s *actionStore) peekID(id, userID string) (pendingAction, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.items {
		if item.id == id && item.userID == userID {
			return item, true
		}
	}
	return pendingAction{}, false
}

func (s *actionStore) takeID(id, userID string) (pendingAction, bool, error) {
	s.mu.Lock()
	var token string
	for key, item := range s.items {
		if item.id == id {
			token = key
		}
	}
	s.mu.Unlock()
	if token == "" {
		return pendingAction{}, false, nil
	}
	return s.take(token, userID)
}

func (s *actionStore) expire(now time.Time) []pendingAction {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []pendingAction{}
	for key, item := range s.items {
		if now.After(item.expires) {
			out = append(out, item)
			delete(s.items, key)
		}
	}
	return out
}

// settleWaitingRun updates the run that ended on a card once the card is
// answered from the waiting list: its step becomes completed, failed or
// cancelled, and a run with no card left stops waiting. Without it the run
// stayed "waiting for your confirmation" until stopped by hand.
func (s *Service) settleWaitingRun(ctx context.Context, userID, conversationID, tool, stepStatus string) {
	if !s.runsStored() || conversationID == "" {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var runID string
	var waiting int
	if err := s.db.QueryRowContext(writeCtx, `SELECT id,waiting FROM ai_runs WHERE user_id=? AND conversation_id=? AND status=? ORDER BY started_at DESC LIMIT 1`, userID, conversationID, RunWaiting).Scan(&runID, &waiting); err != nil {
		return
	}
	var seq int
	err := s.db.QueryRowContext(writeCtx, `SELECT seq FROM ai_run_steps WHERE run_id=? AND status='waiting' AND tool=? ORDER BY seq LIMIT 1`, runID, tool).Scan(&seq)
	if err != nil {
		err = s.db.QueryRowContext(writeCtx, `SELECT seq FROM ai_run_steps WHERE run_id=? AND status='waiting' ORDER BY seq LIMIT 1`, runID).Scan(&seq)
	}
	if err == nil {
		_, _ = s.db.ExecContext(writeCtx, `UPDATE ai_run_steps SET status=? WHERE run_id=? AND seq=?`, stepStatus, runID, seq)
	}
	if waiting > 0 {
		waiting--
	}
	now := formatTime(time.Now())
	if waiting > 0 {
		_, _ = s.db.ExecContext(writeCtx, `UPDATE ai_runs SET waiting=?, updated_at=? WHERE id=?`, waiting, now, runID)
		return
	}
	status := RunDone
	if stepStatus == "failed" {
		status = RunFailed
	}
	_, _ = s.db.ExecContext(writeCtx, `UPDATE ai_runs SET waiting=0, status=?, updated_at=?, finished_at=? WHERE id=? AND status=?`, status, now, now, runID, RunWaiting)
}
