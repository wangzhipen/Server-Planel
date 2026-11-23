package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Headless runs (DA11): one task from a script or CI, `panelctl ai run` or
// POST /api/v8/ai/runs, in a workspace, streamed as the same events as chat
// and ended with a "run.result" event. Nobody is there to click a card, so
// the permission mode decides what happens to changes: plan only reads,
// default puts each change on the owner's "waiting for me" list, auto runs
// L2 changes itself and still holds L3 ones.

// HeadlessRun is one task without a conversation window.
type HeadlessRun struct {
	UserID string
	Role   string
	Prompt string
	// Workspace is a workspace id, or "<hostId>:<root>" of one the person
	// already opened.
	Workspace      string
	PermissionMode string
	ProviderID     string
	Model          string
	MaxTokens      int64
	// ReadOnly forces plan mode (a token with only the read scope).
	ReadOnly bool
}

// HeadlessResult is the last event of a headless run.
type HeadlessResult struct {
	Type           string   `json:"type"`
	Status         string   `json:"status"` // done | failed | over_budget
	Content        string   `json:"content"`
	Tools          []string `json:"tools"`
	Tokens         int64    `json:"tokens"`
	ElapsedMS      int64    `json:"elapsedMs"`
	WorkspaceID    string   `json:"workspaceId,omitempty"`
	PermissionMode string   `json:"permissionMode"`
	Error          string   `json:"error,omitempty"`
}

const (
	headlessDefaultTokens = 2_000_000
	headlessMaxTokens     = 20_000_000
	headlessMaxPrompt     = 20_000
)

var (
	ErrHeadlessPrompt = errorText("任务描述不能为空，最长 20000 字符")
	ErrHeadlessMode   = errorText("permission-mode 只能是 plan、default 或 auto")
)

// ResolveWorkspace finds one of the person's workspaces by id or by
// "<hostId>:<root>".
func (s *Service) ResolveWorkspace(ctx context.Context, userID, ref string) (Workspace, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Workspace{}, ErrInvalid
	}
	if ws, err := s.Workspace(ctx, userID, ref); err == nil {
		return ws, nil
	} else if !errors.Is(err, ErrWorkspaceNotFound) {
		return Workspace{}, err
	}
	hostID, root, ok := strings.Cut(ref, ":")
	if !ok || strings.TrimSpace(root) == "" {
		return Workspace{}, ErrWorkspaceNotFound
	}
	root = strings.TrimRight(strings.TrimSpace(root), "/")
	list, err := s.Workspaces(ctx, userID)
	if err != nil {
		return Workspace{}, err
	}
	for _, ws := range list {
		if ws.HostID == strings.TrimSpace(hostID) && strings.TrimRight(ws.Root, "/") == root {
			return ws, nil
		}
	}
	return Workspace{}, ErrWorkspaceNotFound
}

// headlessAutonomy maps a permission mode to what a run without a person
// may do.
func headlessAutonomy(mode string, readOnly bool) (string, string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = PermissionPlan
	}
	if readOnly {
		mode = PermissionPlan
	}
	switch mode {
	case PermissionPlan:
		return mode, HeadlessReadOnly, nil
	case PermissionDefault:
		return mode, HeadlessConfirm, nil
	case PermissionAuto:
		return mode, HeadlessAuto, nil
	}
	return "", "", ErrHeadlessMode
}

// RunHeadless runs one task and streams its events to output, ending with
// the run.result event. The error is for the caller's log; the result event
// is written either way once the run started.
func (s *Service) RunHeadless(ctx context.Context, run HeadlessRun, output io.Writer) (HeadlessResult, error) {
	prompt := strings.TrimSpace(run.Prompt)
	if strings.TrimSpace(run.UserID) == "" || prompt == "" || len([]rune(prompt)) > headlessMaxPrompt {
		return HeadlessResult{}, ErrHeadlessPrompt
	}
	mode, autonomy, err := headlessAutonomy(run.PermissionMode, run.ReadOnly)
	if err != nil {
		return HeadlessResult{}, err
	}
	request := ChatRequest{
		ProviderID:     run.ProviderID,
		Model:          run.Model,
		ContextType:    "ai-headless",
		Mode:           ModeStandard,
		Headless:       true,
		Autonomy:       autonomy,
		PermissionMode: mode,
		UserRole:       run.Role,
		Messages:       []ChatMessage{{Role: "user", Content: prompt}},
	}
	if mode == PermissionPlan {
		// Read-only through autonomy; plan mode's "present a plan and wait"
		// has nobody to wait for.
		request.PermissionMode = ""
	}
	memory := false
	request.Memory = &memory
	result := HeadlessResult{Type: "run.result", PermissionMode: mode}
	if strings.TrimSpace(run.Workspace) != "" {
		ws, err := s.ResolveWorkspace(ctx, run.UserID, run.Workspace)
		if err != nil {
			return HeadlessResult{}, err
		}
		request.WorkspaceID, request.HostID, result.WorkspaceID = ws.ID, ws.HostID, ws.ID
	}
	limit := run.MaxTokens
	if limit <= 0 {
		limit = headlessDefaultTokens
	}
	limit = min(limit, headlessMaxTokens)
	started := time.Now()
	ctx, meter := withUsageMeter(ctx)
	meter.setCap(limit)
	collector := &eventCollector{}
	streamErr := s.Stream(ctx, run.UserID, request, &headlessTee{collector: collector, output: output})
	_, _, tokens, _ := meter.Totals()
	result.Content = strings.TrimSpace(reasoningFilter{}.Strip(collector.content()))
	result.Tools, result.Tokens, result.ElapsedMS = collector.toolNames(), tokens, time.Since(started).Milliseconds()
	switch {
	case errors.Is(streamErr, ErrRunBudget):
		result.Status, result.Error = "over_budget", fmt.Sprintf("用完了这次运行的 Token 上限（%d）", limit)
	case streamErr != nil:
		result.Status, result.Error = "failed", streamErr.Error()
	case collector.failure() != "":
		result.Status, result.Error = "failed", collector.failure()
	default:
		result.Status = "done"
	}
	encoded, _ := json.Marshal(result)
	_, _ = fmt.Fprintf(output, "data: %s\n\n", encoded)
	if flusher, ok := output.(interface{ Flush() }); ok {
		flusher.Flush()
	}
	if streamErr == nil && result.Error != "" {
		streamErr = errors.New(result.Error)
	}
	return result, streamErr
}

// headlessTee gives the events to the collector and the caller, flushing.
type headlessTee struct {
	collector *eventCollector
	output    io.Writer
}

func (t *headlessTee) Write(p []byte) (int, error) {
	_, _ = t.collector.Write(p)
	return t.output.Write(p)
}

func (t *headlessTee) Flush() {
	if flusher, ok := t.output.(interface{ Flush() }); ok {
		flusher.Flush()
	}
}
