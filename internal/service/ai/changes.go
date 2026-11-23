package ai

import (
	"context"
	"strings"
	"time"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Changes lists the changes the assistant made for this user, optionally on
// one host the user can still reach.
func (s *Service) Changes(ctx context.Context, actor hosts.User, hostID string, limit int) ([]core.ChangeRecord, error) {
	engine, err := s.runEngine()
	if err != nil {
		return nil, err
	}
	if err := s.authorizeHost(actor, hostID); err != nil {
		return nil, err
	}
	return engine.Changes(ctx, actor.ID, hostID, limit)
}

// UndoRecordedChange reverses one recorded change. The click is the approval; the
// stored plan runs on the server after the host is authorized again, and a
// note goes into the conversation so the model knows.
func (s *Service) UndoRecordedChange(ctx context.Context, actor hosts.User, changeID, conversationID, note string) (core.ChangeRecord, any, error) {
	engine, err := s.runEngine()
	if err != nil {
		return core.ChangeRecord{}, nil, err
	}
	record, err := engine.Change(ctx, actor.ID, changeID)
	if err != nil {
		return core.ChangeRecord{}, nil, err
	}
	if err := s.authorizeHostLevel(actor, record.HostID, hosts.LevelOperate); err != nil {
		return record, nil, err
	}
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	defer cancel()
	record, value, runErr := engine.UndoChangeByID(runCtx, actor.ID, actor.Role, changeID)
	outcome := "success"
	if runErr != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "ai.change.undo", HostID: record.HostID, Target: record.Tool + " " + record.ID, Outcome: outcome, Message: firstLine(record.Summary)})
	if runErr == nil && strings.TrimSpace(note) != "" {
		_ = engine.AppendNote(ctx, actor.ID, conversationID, record.HostID, actionNotePrefix+note+"\n用户撤销了这次修改。")
	}
	return record, value, runErr
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if len(line) > 200 {
		line = strings.ToValidUTF8(line[:200], "")
	}
	return line
}
