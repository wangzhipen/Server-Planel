package mcpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

// RunsPath takes headless AI runs (DA11) from scripts and CI, authenticated
// with the same access tokens as this MCP server: `panelctl ai run` posts
// here. A signed-in browser reaches the same path through the session API.
const RunsPath = "/api/v8/ai/runs"

// RunTool names headless runs in a token's tool list: a token limited to
// some tools may start runs only when the list names it.
const RunTool = "ai_run"

// RunRequest is the body of a headless run.
type RunRequest struct {
	Prompt         string `json:"prompt"`
	Workspace      string `json:"workspace,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	MaxTokens      int64  `json:"maxTokens,omitempty"`
	ProviderID     string `json:"providerId,omitempty"`
	Model          string `json:"model,omitempty"`
}

// IsRunRequest says whether a request is a token-authenticated headless run
// (the session API answers the same path for the browser).
func IsRunRequest(request *http.Request) bool {
	return request.URL.Path == RunsPath && strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")), "spm_")
}

// ServeRun runs one task for a token's owner and streams it as server-sent
// events, ending with a run.result event.
func (s *Server) ServeRun(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if request.Method != http.MethodPost {
		writer.Header().Set("Allow", "POST")
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s == nil || s.AI == nil {
		http.Error(writer, "AI unavailable", http.StatusServiceUnavailable)
		return
	}
	s.init()
	secret := strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
	token, err := s.AI.MCPTokenUser(request.Context(), secret)
	if err != nil {
		writer.Header().Set("WWW-Authenticate", `Bearer realm="server-panel-mcp"`)
		http.Error(writer, "invalid or expired access token", http.StatusUnauthorized)
		return
	}
	remote := clientIP(request)
	if !token.AllowsIP(remote) {
		audit.RecordBestEffort(request.Context(), s.Audit, audit.Event{UserID: token.UserID, Action: "ai.run.denied", Target: token.Name, Outcome: "failed", Message: "access token " + token.Name + " [" + token.ID + "] used from " + remote + ", outside its allowed addresses"})
		http.Error(writer, "this token may not be used from your address", http.StatusForbidden)
		return
	}
	if len(token.Clusters) > 0 || len(token.Projects) > 0 || (len(token.Tools) > 0 && !slices.Contains(token.Tools, RunTool)) {
		http.Error(writer, "this token is limited to some tools; add "+RunTool+" to its tool list to start AI runs", http.StatusForbidden)
		return
	}
	if !s.rate.allow(token.ID, token.Rate()) {
		http.Error(writer, "too many requests", http.StatusTooManyRequests)
		return
	}
	username, role := token.Username, "readonly"
	if s.User != nil {
		if username, role, err = s.User(request.Context(), token.UserID); err != nil {
			http.Error(writer, "the token owner is disabled", http.StatusUnauthorized)
			return
		}
	}
	var input RunRequest
	if err := json.NewDecoder(io.LimitReader(request.Body, 64<<10)).Decode(&input); err != nil {
		http.Error(writer, "invalid request body", http.StatusBadRequest)
		return
	}
	// A read token, an approval-only token or a read-only account only reads.
	readOnly := token.Scope != "operate" || token.Approval || role == "readonly"
	run := ai.HeadlessRun{UserID: token.UserID, Role: role, Prompt: input.Prompt, Workspace: input.Workspace, PermissionMode: input.PermissionMode, ProviderID: input.ProviderID, Model: input.Model, MaxTokens: input.MaxTokens, ReadOnly: readOnly}
	if len(token.Hosts) > 0 {
		if strings.TrimSpace(input.Workspace) == "" {
			http.Error(writer, "this token is limited to some hosts; name a workspace on one of them", http.StatusForbidden)
			return
		}
		ws, err := s.AI.ResolveWorkspace(request.Context(), token.UserID, input.Workspace)
		if err != nil {
			http.Error(writer, "workspace not found", http.StatusNotFound)
			return
		}
		if !slices.Contains(token.Hosts, ws.HostID) {
			http.Error(writer, "this token may not reach that workspace's host", http.StatusForbidden)
			return
		}
	}
	StreamRun(writer, request, s.AI, run, func(result ai.HeadlessResult, err error) {
		outcome := "success"
		if err != nil {
			outcome = "failed"
		}
		audit.RecordBestEffort(request.Context(), s.Audit, audit.Event{UserID: token.UserID, Username: username, Role: role, Action: "ai.run.headless", Target: firstNonEmpty(result.WorkspaceID, input.Workspace), Outcome: outcome, Message: "headless AI run with token " + token.Name + " [" + token.ID + "] from " + remote + ", mode " + result.PermissionMode})
	})
}

// StreamRun answers a validated headless run: a refusal before the run
// starts is a plain HTTP error; after that everything is in the stream.
func StreamRun(writer http.ResponseWriter, request *http.Request, service *ai.Service, run ai.HeadlessRun, done func(ai.HeadlessResult, error)) {
	if _, _, err := validateRun(run); err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(run.Workspace) != "" {
		if _, err := service.ResolveWorkspace(request.Context(), run.UserID, run.Workspace); err != nil {
			http.Error(writer, "workspace not found", http.StatusNotFound)
			return
		}
	}
	writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache, no-transform")
	writer.Header().Set("X-Accel-Buffering", "no")
	writer.WriteHeader(http.StatusOK)
	flushing := &flushWriter{writer: writer}
	flushing.Flush()
	result, err := service.RunHeadless(request.Context(), run, flushing)
	if done != nil {
		done(result, err)
	}
}

func validateRun(run ai.HeadlessRun) (string, string, error) {
	if strings.TrimSpace(run.Prompt) == "" || len([]rune(strings.TrimSpace(run.Prompt))) > 20_000 {
		return "", "", ai.ErrHeadlessPrompt
	}
	switch strings.ToLower(strings.TrimSpace(run.PermissionMode)) {
	case "", ai.PermissionPlan, ai.PermissionDefault, ai.PermissionAuto:
		return run.Prompt, run.PermissionMode, nil
	}
	return "", "", ai.ErrHeadlessMode
}

type flushWriter struct{ writer http.ResponseWriter }

func (f *flushWriter) Write(p []byte) (int, error) { return f.writer.Write(p) }

func (f *flushWriter) Flush() {
	if flusher, ok := f.writer.(http.Flusher); ok {
		flusher.Flush()
	}
}

