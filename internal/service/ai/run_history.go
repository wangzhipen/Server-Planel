package ai

// Recorded runs for the task center and the desktop client: history,
// detail, pause, continue, and continuing runs a panel restart interrupted.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// RunHistory lists the actor's recent runs.
func (s *Service) RunHistory(ctx context.Context, actor hosts.User, limit int) ([]core.RunRecord, error) {
	engine, err := s.runEngine()
	if err != nil {
		return nil, err
	}
	return engine.RunHistory(ctx, actor.ID, limit)
}

// RunDetail is one of the actor's runs with its steps.
func (s *Service) RunDetail(ctx context.Context, actor hosts.User, runID string) (core.RunRecord, []core.RunStep, error) {
	engine, err := s.runEngine()
	if err != nil {
		return core.RunRecord{}, nil, err
	}
	return engine.StoredRun(ctx, actor.ID, runID)
}

// PauseRun stops the actor's run so it can be continued later.
func (s *Service) PauseRun(actor hosts.User, runID string) error {
	engine, err := s.runEngine()
	if err != nil {
		return err
	}
	return engine.PauseRun(actor.ID, runID)
}

// RetryProviderNow ends the actor's run's wait for its model service, so it
// asks again at once. It reports whether the run was waiting.
func (s *Service) RetryProviderNow(actor hosts.User, runID string) (bool, error) {
	engine, err := s.runEngine()
	if err != nil {
		return false, err
	}
	return engine.WakeProviderPause(actor.ID, runID)
}

// ResumeRun continues one of the actor's paused, interrupted or failed runs
// under the same id. The host check is made again with the actor's access
// now, not when the run started.
func (s *Service) ResumeRun(ctx context.Context, actor hosts.User, runID string, failure func(error) []byte) (*core.Run, error) {
	engine, err := s.runEngine()
	if err != nil {
		return nil, err
	}
	record, request, err := engine.ResumeRequest(ctx, actor.ID, runID)
	if err != nil {
		return nil, err
	}
	if err := s.authorizeHost(actor, record.HostID); err != nil {
		return nil, err
	}
	// A resume that had to take a new id (the old one still busy) is a new
	// run of the same conversation.
	run, err := s.startChat(ctx, engine, actor, request, request.RequestID == runID, failure)
	if err == nil {
		audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "ai.run.resume", HostID: record.HostID, Target: runID, Outcome: "success", Message: record.Status})
	}
	return run, err
}

// ResumeInterrupted runs once after startup. Runs that were interrupted
// while reading continue as their user (with the user's current role and
// host access); runs interrupted in the middle of a change stay stopped and
// are reported for a person to check. It never stops the panel from starting.
func (s *Service) ResumeInterrupted(ctx context.Context, failure func(error) []byte) {
	engine, err := s.runEngine()
	if err != nil {
		return
	}
	resume, attention, err := engine.RecoverRuns(ctx)
	if err != nil {
		slog.Warn("AI run recovery failed", "error", err)
		return
	}
	for _, record := range attention {
		audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: record.UserID, Action: "ai.run.attention", HostID: record.HostID, Target: record.ID, Outcome: "failed", Message: "a change was executing when the panel restarted"})
	}
	for _, record := range resume {
		if record.Kind != "chat" {
			// Diagnostics and tasks are cheap to start again by hand; only
			// conversations carry a request to continue.
			continue
		}
		role, err := engine.CurrentRole(ctx, record.UserID)
		if err != nil || strings.TrimSpace(role) == "" {
			slog.Warn("AI run not continued: user unavailable", "run", record.ID)
			continue
		}
		actor := hosts.User{ID: record.UserID, Role: role}
		if _, err := s.ResumeRun(ctx, actor, record.ID, failure); err != nil && !errors.Is(err, core.ErrRunBusy) {
			slog.Warn("AI run not continued", "run", record.ID, "error", err)
		}
		// Let each continuation settle before the next one starts.
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
