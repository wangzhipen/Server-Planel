package ai

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	maxChatMessages = 40
	maxMessageChars = 8000
	// maxToolRounds bounds one agentic turn: the model may chain several
	// read-only probes (metrics -> diagnose -> logs) before answering. A
	// fleet-wide check-up easily needs more than eight. A long task with an
	// open checklist is given more, in steps of this size (long_task.go).
	maxToolRounds   = 16
	maxProviderBody = 8 << 20
	// Some reverse proxies and browser fetch implementations buffer very small
	// chunked responses even when the handler flushes. Keep each SSE frame
	// comfortably above that threshold with an ignorable comment so real stage
	// events reach the UI while context/provider work is still running.
	streamFlushPaddingSize = 1024
	// Hosted reasoning models may spend more than a minute preparing a
	// response when the read-only host context is attached. Keep streaming
	// requests bounded without rejecting a healthy, slower provider.
	providerStreamTimeout = 600 * time.Second
)

type requestIDContextKey struct{}

// WithRequestID attaches the gateway request identifier to an AI context.
// The identifier is used only for privacy-safe timing correlation.
func WithRequestID(ctx context.Context, requestID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, requestIDContextKey{}, strings.TrimSpace(requestID))
}

func requestID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	value, _ := ctx.Value(requestIDContextKey{}).(string)
	return value
}

type streamEvent struct {
	Type      string `json:"type"`
	Content   string `json:"content,omitempty"`
	Reasoning string `json:"reasoning,omitempty"`
	ToolName  string `json:"toolName,omitempty"`
	Status    string `json:"status,omitempty"`
	Time      string `json:"time,omitempty"`
	Host      string `json:"host,omitempty"`
	Result    any    `json:"result,omitempty"`
	RequestID string `json:"requestId,omitempty"`
	ElapsedMS int64  `json:"elapsedMs,omitempty"`
	Stage     string `json:"stage,omitempty"`
}

// streamSink serializes SSE writes and emits a transport-level keepalive while
// a slow read tool or provider holds the request open. Keepalives contain no
// assistant content and stop as soon as the request context is canceled.
type streamSink struct {
	mu   sync.Mutex
	w    io.Writer
	ctx  context.Context
	done chan struct{}
}

func newStreamSink(ctx context.Context, w io.Writer) *streamSink {
	s := &streamSink{w: w, ctx: ctx, done: make(chan struct{})}
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.mu.Lock()
				_, _ = io.WriteString(s.w, ": v8-ping\n\n")
				if flusher, ok := s.w.(interface{ Flush() }); ok {
					flusher.Flush()
				}
				s.mu.Unlock()
			case <-ctx.Done():
				return
			case <-s.done:
				return
			}
		}
	}()
	return s
}

func (s *streamSink) Close() {
	if s != nil {
		close(s.done)
	}
}
func (s *streamSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}
func (s *streamSink) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if flusher, ok := s.w.(interface{ Flush() }); ok {
		flusher.Flush()
	}
}

func (s *Service) Stream(ctx context.Context, userID string, input ChatRequest, output io.Writer) (err error) {
	if err := s.ready(); err != nil {
		return err
	}
	if strings.TrimSpace(userID) == "" || output == nil {
		return ErrInvalid
	}
	input.UserID = userID
	started := s.cfg.Now().UTC()
	sink := newStreamSink(ctx, output)
	defer sink.Close()
	output = sink
	if strings.TrimSpace(input.RequestID) == "" {
		input.RequestID = requestID(ctx)
		if input.RequestID == "" {
			input.RequestID = uuid.NewString()
		}
	}
	if requestID(ctx) == "" && strings.TrimSpace(input.RequestID) != "" {
		ctx = WithRequestID(ctx, input.RequestID)
	}
	// A tool that waits (for the user's client to come back, DA0) tells the
	// page why through the same stream.
	statusOutput, statusRequest := output, input.RequestID
	ctx = WithRunStatus(ctx, func(status string, result map[string]any) {
		_ = writeEvent(statusOutput, streamEvent{Type: "status", Status: status, RequestID: statusRequest, Result: result})
	})
	// The working folder picked for the conversation and the computer the
	// run came from (DA1).
	if input.Client != nil && clientDeviceID.MatchString(strings.TrimSpace(input.Client.Device)) && !input.Headless {
		ctx = WithClientDevice(ctx, strings.TrimSpace(input.Client.Device))
	}
	// Tools a turn runs (agent_task) find their conversation here.
	if input.ConversationID != "" {
		ctx = withRunConversation(ctx, input.ConversationID)
	}
	if id := strings.TrimSpace(input.WorkspaceID); id != "" && s.extensions() {
		// An explicit but unavailable project must never fall back to one
		// that happened to be used earlier. A desktop folder may accompany
		// a remote host, for example when deploying a local project.
		ws, err := s.Workspace(ctx, userID, id)
		if err != nil && !errors.Is(err, ErrWorkspaceNotFound) {
			return err
		}
		if err != nil || (ws.Backend != WorkspaceOnClient && input.HostID != "" && ws.HostID != input.HostID) {
			return errorText("所选工作区不可用或不属于当前主机，请重新选择项目")
		}
		ctx = WithActiveWorkspace(ctx, id)
		s.NoteRunWorkspace(ctx, userID, id)
	}
	// Use the same workspace snapshot for hooks, skills and the tool list.
	// A second conversation on the host may have opened a different project.
	var runWorkspaces []Workspace
	if input.SubAgent != nil {
		runWorkspaces = input.SubAgent.Workspaces
	} else {
		runWorkspaces = s.conversationWorkspaces(ctx, userID, input.ConversationID)
	}
	// The permission mode (DA6) and where the run's hooks run.
	if !input.Headless && input.SubAgent == nil {
		ctx, runWorkspaces = scopeHostProject(ctx, input, runWorkspaces)
		input.PermissionMode = NormalizePermissionMode(input.PermissionMode, input.Autonomy)
		if input.PermissionMode == PermissionAuto {
			input.Autonomy = "auto"
		} else if input.Autonomy == "auto" {
			input.Autonomy = ""
		}
		hookWorkspace := ActiveWorkspace(ctx)
		if hookWorkspace == "" && len(runWorkspaces) > 0 {
			hookWorkspace = recentHostWorkspace(runWorkspaces, input.HostID)
			if hookWorkspace != "" {
				ctx = WithActiveWorkspace(ctx, hookWorkspace)
			} else if input.HostID == "" {
				// Client workspaces keep their hooks, but are never picked implicitly.
				hookWorkspace = runWorkspaces[0].ID
			}
		}
		ctx = withHookScope(ctx, &hookScope{userID: userID, role: input.UserRole, workspaceID: hookWorkspace})
		if input.ReviewEdits {
			ctx = WithReviewEdits(ctx, input.ConversationID)
		}
	} else if input.SubAgent != nil {
		input.PermissionMode = PermissionDefault
		if scope := hookScopeFrom(ctx); scope != nil {
			ctx = withHookScope(ctx, &hookScope{userID: scope.userID, role: scope.role, workspaceID: ActiveWorkspace(ctx), toolsOnly: true})
		}
	} else {
		input.PermissionMode = PermissionDefault
		ctx = withHookScope(ctx, nil)
	}
	s.annotateTrace(input.RequestID, input)
	if !s.beginRequest(input.RequestID) {
		return ErrDuplicateRequest
	}
	defer s.endRequest(input.RequestID)
	defer func() {
		if err != nil && output != nil {
			status := "failed"
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				status = "canceled"
			}
			if s.cfg.Trace != nil {
				s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: "error", ElapsedMS: time.Since(started).Milliseconds(), Detail: truncate(redact(err.Error()), 240)})
			}
			_ = s.emitStatus(ctx, output, started, status)
		}
	}()
	if len(input.Messages) == 0 || len(input.Messages) > maxChatMessages {
		return ErrInvalid
	}
	if !validImages(input.Images) {
		return ErrInvalid
	}
	if input.Headless && s.cfg.ResolveUser != nil {
		role, err := s.cfg.ResolveUser(ctx, userID)
		if err != nil {
			return ErrActionDenied
		}
		input.UserRole = role
	}
	input.Mode = NormalizeMode(input.Mode, input.Reasoning)
	input.Reasoning = input.Mode == ModeDeep
	useMemory := input.Memory == nil || *input.Memory
	lastUserMessage := input.Messages[len(input.Messages)-1]
	if lastUserMessage.Role != "user" {
		return ErrInvalid
	}
	var priorUserMessage *Message
	reusedUserTurn := false
	if input.ConversationID != "" {
		if err := s.validateConversationHost(ctx, userID, input.ConversationID, input.HostID); err != nil {
			return err
		}
		if input.Regenerate && len(input.Images) == 0 {
			recent, err := listMessages(ctx, s.db, userID, input.ConversationID, 40, LatestMessages)
			if err != nil {
				return err
			}
			for i := len(recent) - 1; i >= 0; i-- {
				if recent[i].Role == "user" {
					if recent[i].Content == lastUserMessage.Content {
						input.Images = recent[i].Images
					}
					break
				}
			}
		}
		userMessageID := requestMessageID(userID, input.ConversationID, input.RequestID, "user")
		existingUser, lookupErr := getMessageByID(ctx, s.db, userID, input.ConversationID, userMessageID)
		if lookupErr == nil {
			if existingUser.Role != "user" || existingUser.Content != lastUserMessage.Content || !slices.Equal(existingUser.Images, input.Images) || existingUser.HostID != input.HostID || existingUser.ContextType != input.ContextType {
				return ErrDuplicateRequest
			}
			priorUserMessage = &existingUser
			reusedUserTurn = true
		} else if !errors.Is(lookupErr, sql.ErrNoRows) {
			return lookupErr
		}
		assistantMessageID := requestMessageID(userID, input.ConversationID, input.RequestID, "assistant")
		existingAssistant, assistantErr := getMessageByID(ctx, s.db, userID, input.ConversationID, assistantMessageID)
		if assistantErr == nil {
			if priorUserMessage == nil || existingAssistant.Role != "assistant" {
				return ErrDuplicateRequest
			}
			if strings.HasSuffix(existingAssistant.Content, partialSuffix) {
				return errIncompleteAnswer
			}
			return replayCompletedResponse(ctx, output, started, existingAssistant.Content)
		}
		if !errors.Is(assistantErr, sql.ErrNoRows) {
			return assistantErr
		}
	}
	if err = s.emitStatus(ctx, output, started, "accepted"); err != nil {
		return err
	}
	s.metric("server_panel_ai_requests_total", 1, true)
	defer func() {
		if s.cfg.Metric != nil {
			_ = s.cfg.Metric("server_panel_ai_request_duration_seconds", time.Since(started).Seconds(), nil, false)
		}
	}()
	if err = s.emitStatus(ctx, output, started, "context_prepare"); err != nil {
		return err
	}
	if err = s.emitStatus(ctx, output, started, "memory_loading"); err != nil {
		return err
	}
	providerID := strings.TrimSpace(input.ProviderID)
	if providerID == "" {
		providerID = s.cfg.ProviderID
	}
	if err = s.emitStatus(ctx, output, started, "provider_resolving"); err != nil {
		return err
	}
	// A short read-only question goes to the light model when the settings
	// say so and the person did not pick another model or deep mode.
	if routedProvider, routedModel, ok := s.lightChatTarget(ctx, input, providerID, lastUserMessage.Content); ok {
		providerID, input.Model = routedProvider, routedModel
		if err = s.emitStatus(ctx, output, started, "light_model"); err != nil {
			return err
		}
	}
	baseURL, apiKey, defaultModel, providerReasoning, resolveErr := s.resolveProvider(ctx, providerID)
	if resolveErr != nil || strings.TrimSpace(apiKey) == "" || strings.TrimSpace(baseURL) == "" {
		return ErrProviderUnavailable
	}
	if err := s.checkBudget(ctx); err != nil {
		return err
	}
	if s.HostAIAccess(ctx, input.HostID) == HostAIOff {
		return ErrHostAIOff
	}
	var meter *usageMeter
	ctx, meter = withUsageMeter(ctx)
	ctx = withProviderRetryBudget(ctx)
	// Never allow the plaintext key to appear in returned errors or logs.
	deferredRedact := func(err error) error {
		if err == nil {
			return nil
		}
		for _, safe := range []error{ErrProviderUnavailable, ErrProviderAuth, ErrProviderQuota, ErrProviderModel, ErrProviderTimeout, ErrProviderContext, ErrProviderOutcomeUnknown, ErrProviderRetryBudget, ErrReasoningEffortUnavailable, ErrInvalid, ErrUnavailable, ErrDuplicateRequest, ErrBudgetExceeded, ErrRunBudget, ErrHostAIOff} {
			if errors.Is(err, safe) {
				return safe
			}
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return errors.New(redact(err.Error(), apiKey))
	}
	model := strings.TrimSpace(input.Model)
	if model == "" {
		model = defaultModel
	}
	if model == "" || len(model) > 160 {
		return ErrInvalid
	}
	if err := s.ValidateReasoningEffort(ctx, providerID, model, input.ReasoningEffort); err != nil {
		return err
	}
	if s.extensions() {
		backup := s.Fallback(ctx)
		if backup.ProviderID != "" && (backup.ProviderID != providerID || (backup.Model != "" && backup.Model != model)) {
			reserveProviderFallback(ctx)
		}
	}
	// A failed turn still spent tokens on the rounds that did complete.
	defer func() {
		if err != nil && meter.calls > 0 && !meter.recorded {
			code := "AI_REQUEST_FAILED"
			if errors.Is(err, context.Canceled) {
				code = "AI_REQUEST_CANCELED"
			}
			_ = s.recordTurnUsage(ctx, usageRecord{UserID: userID, ConversationID: usageConversation(ctx, input), ProviderID: providerID, Model: model, LatencyMS: sqlInt64(time.Since(started).Milliseconds()), Streaming: true, Success: false, ErrorCode: code, Purpose: turnPurpose(input)})
		}
	}()
	if meter.guard == nil {
		meter.guard, err = s.taskBudgetGuard(ctx, userID, input, providerID, model)
		if err != nil {
			return fmt.Errorf("AI conversation budget unavailable: %w", err)
		}
	}
	persistQuestion := func() error {
		if input.ConversationID != "" && priorUserMessage == nil {
			persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			if input.Regenerate {
				// A regenerated answer replaces the previous one instead of
				// leaving two copies of the turn for the transcript to guess at.
				dropLastTurn(persistCtx, s.db, userID, input.ConversationID, lastUserMessage.Content)
			} else if input.ReplaceQuestion != "" {
				// An edited question replaces the turn it was edited from; only
				// when that is still the last one, so nothing else is lost.
				dropLastTurn(persistCtx, s.db, userID, input.ConversationID, input.ReplaceQuestion)
			}
			_, inserted, persistErr := s.addMessageOnce(persistCtx, userID, input.ConversationID, Message{ID: requestMessageID(userID, input.ConversationID, input.RequestID, "user"), Role: "user", Content: lastUserMessage.Content, Images: input.Images, Model: model, ProviderID: providerID, HostID: input.HostID, ContextType: input.ContextType})
			cancel()
			if persistErr != nil {
				return persistErr
			}
			if !inserted {
				persisted, lookupErr := getMessageByID(ctx, s.db, userID, input.ConversationID, requestMessageID(userID, input.ConversationID, input.RequestID, "user"))
				if lookupErr != nil || persisted.Content != lastUserMessage.Content || persisted.HostID != input.HostID || persisted.ContextType != input.ContextType {
					return ErrDuplicateRequest
				}
				priorUserMessage = &persisted
				reusedUserTurn = true
			} else {
				priorUserMessage = &Message{ID: requestMessageID(userID, input.ConversationID, input.RequestID, "user"), Role: "user", Content: lastUserMessage.Content, HostID: input.HostID, ContextType: input.ContextType}
			}
		}
		return nil
	}
	// An exhausted task must not contact a host or MCP server, or run
	// workspace hooks. Keep its question and budget receipt in the chat.
	if meter.overCap() || (meter.guard != nil && meter.guard.now(meter).share() >= 1) {
		if err := persistQuestion(); err != nil {
			return err
		}
		return s.streamWithoutMCP(ctx, userID, input, baseURL, apiKey, model, providerID, nil, output, started, deferredRedact)
	}
	_ = providerReasoning
	if err = s.emitStatus(ctx, output, started, "collecting_context"); err != nil {
		return err
	}
	// Panel-owned tools (fleet overview, metrics, diagnostics, confirmed host
	// commands, memory) are always offered so the model can gather evidence on
	// its own; host-bound MCP tools are added when a host is selected. The
	// model decides whether a tool is needed, and every mutation still stops
	// at a human confirmation.
	spent := func(stage string) {
		if s.cfg.Trace != nil {
			s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: stage, ElapsedMS: time.Since(started).Milliseconds()})
		}
	}
	// The tools (skills, the person's MCP servers) see the run's workspaces.
	ctx = WithRunWorkspaces(ctx, runWorkspaces)
	catalogueCtx := s.catalogueContext(ctx, userID, input.UserRole, runWorkspaces)
	catalogue := s.runTools(catalogueCtx, input, useMemory)
	spent("tools_listed")
	if input.PermissionMode == PermissionPlan {
		ctx = withPlanMode(ctx)
	}
	// What a request may carry follows the model's window (AG2).
	window, _ := s.ContextWindow(ctx, providerID, model)
	plan := newContextPlan(model, window)
	if input.ContextWindow > 0 {
		plan = chosenContextPlan(model, input.ContextWindow)
	}
	ctx = withContextPlan(ctx, plan)
	builder := AIContextBuilder{Summary: s.summary, Budget: plan.budget(), Context: s.cfg.Context}
	if s.cfg.Context != nil {
		builder.Context = func(ctx context.Context, userID, role, hostID, page string) (string, error) {
			defer spent("platform_context")
			if projectOnly(ctx, input, lastUserMessage.Content) {
				ctx = context.WithValue(ctx, projectHostContextKey{}, true)
			}
			return s.cfg.Context(ctx, userID, role, hostID, page)
		}
	}
	if useMemory {
		builder.Memory = s.memory
	}
	if err := s.restoreConversationImages(ctx, userID, &input); err != nil {
		return err
	}
	history, dropped, saved := s.compressHistory(ctx, userID, input)
	spent("history_ready")
	if dropped > 0 {
		if err := writeEvent(output, streamEvent{Type: "status", Status: "context_compressed", RequestID: requestID(ctx), Result: map[string]any{"droppedMessages": dropped, "savedTokens": saved}}); err != nil {
			return err
		}
	}
	compact := compactConversation(input, history)
	if compact && input.ConversationID != "" && len(openTodos(s.restoreTodos(ctx, userID, input))) > 0 {
		compact = false
	}
	workspaces := runWorkspaces
	agentSection := ""
	if input.SubAgent != nil {
		workspaces = input.SubAgent.Workspaces
		agentSection = subAgentPrompt(input.SubAgent)
	} else if !input.Headless && len(workspaces) > 0 {
		agentSection = agentsPrompt(s.AgentCatalog(ctx, userID, input.UserRole, workspaces))
	}
	agentSection += skillsPrompt(s.SkillCatalog(catalogueCtx, userID, input.UserRole, workspaces))
	agentSection += modePrompt(input.PermissionMode)
	if workspaceOpenRequired(ctx) {
		agentSection += "\n\n用户指定了新的主机项目路径。先核对主机与项目根目录，已有项目用 ws_open，用户明确要求新建时才用 ws_create。成功打开后再使用返回的工作区，不沿用之前的项目。"
	}
	if input.SubAgent == nil && !input.Headless {
		_, reviewing := ReviewEdits(ctx)
		agentSection += s.reviewSection(ctx, userID, input.ConversationID, reviewing)
	}
	// The user's message goes past the workspace's user_message hooks first.
	if section, err := s.messageHooks(ctx, output, input); err != nil {
		return err
	} else {
		agentSection += section
	}
	built, buildErr := builder.Build(ctx, AIContextBuildRequest{Compact: compact, UserID: input.UserID, Role: input.UserRole, HostID: input.HostID, Page: input.ContextType, PageContext: s.pageForModel(ctx, input), Workspaces: workspaces, Projects: s.projectContexts(ctx, userID, input.UserRole, workspaces), Agents: agentSection, Messages: history, ConversationID: input.ConversationID, Query: input.Messages[len(input.Messages)-1].Content, Reasoning: input.Reasoning})
	if buildErr != nil {
		return buildErr
	}
	messages := built.Messages
	if !useMemory && len(messages) > 0 && messages[0]["role"] == "system" {
		messages[0]["content"] += "\n\n用户关闭了记忆，这次对话不保存长期记忆。用户让你记住什么时，告诉他这次不会保存，打开输入框下方的记忆开关才会保存；不提工具名。"
	}
	if note := clientPromptNote(clientToolsFor(input)); note != "" && len(messages) > 0 && messages[0]["role"] == "system" {
		messages[0]["content"] += note
	}
	ctx = withInitialContext(ctx, built.Profile, messages)
	if err = s.emitStatus(ctx, output, started, "context_ready"); err != nil {
		return err
	}
	if err := persistQuestion(); err != nil {
		return err
	}
	// Explicit memory is best-effort and policy-checked. A rejected secret or a
	// storage outage must never turn an otherwise valid chat into a failure.
	if !reusedUserTurn && useMemory {
		if _, rememberErr := s.RememberExplicit(context.WithoutCancel(ctx), userID, input.HostID, lastUserMessage.Content); rememberErr != nil && !errors.Is(rememberErr, ErrMemoryNotExplicit) && s.cfg.Trace != nil {
			s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: "memory_degraded", ElapsedMS: time.Since(started).Milliseconds()})
		}
	}
	attempt := func(baseURL, apiKey, model, providerID string, output io.Writer, redact func(error) error) error {
		meter.useBudgetModel(providerID, model)
		// Delegated runs inherit the provider actually serving this attempt.
		ctx := withModelChoice(ctx, providerID, model)
		if len(catalogue.tools) > 0 {
			if err := s.emitStatus(ctx, output, started, "capability_check"); err != nil {
				return err
			}
			if err := s.emitStatus(ctx, output, started, "tools_running"); err != nil {
				return err
			}
			// Unknown providers try native tools once and fall back on rejection.
			if capability, known := s.ProviderCapability(ctx, providerID, model); known && !capability.Tools {
				return s.streamWithFallbackMCP(ctx, userID, input, baseURL, apiKey, model, providerID, messages, catalogue, output, started, redact)
			}
			return s.streamWithMCP(ctx, userID, input, baseURL, apiKey, model, providerID, messages, catalogue, output, started, redact)
		}
		return s.streamWithoutMCP(ctx, userID, input, baseURL, apiKey, model, providerID, messages, output, started, redact)
	}
	watched := &shownWriter{Writer: output}
	err = attempt(baseURL, apiKey, model, providerID, watched, deferredRedact)
	// The main model failed before showing anything: answer with the backup
	// model instead of an error. Once text or a tool card went out the turn
	// is never repeated, so no action can run twice.
	if err == nil || watched.Shown() || !fallbackWorthy(err) || !s.extensions() {
		return err
	}
	backup := s.Fallback(ctx)
	if backup.ProviderID == "" || (backup.ProviderID == providerID && (backup.Model == "" || backup.Model == model)) {
		return err
	}
	backupURL, backupKey, backupDefault, _, resolveErr := s.resolveProvider(ctx, backup.ProviderID)
	backupModel := backup.Model
	if backupModel == "" {
		backupModel = backupDefault
	}
	if resolveErr != nil || strings.TrimSpace(backupKey) == "" || strings.TrimSpace(backupURL) == "" || backupModel == "" {
		return err
	}
	if err := useProviderFallback(ctx); err != nil {
		return err
	}
	if s.cfg.Trace != nil {
		s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: "provider_fallback", ElapsedMS: time.Since(started).Milliseconds()})
	}
	_ = writeEvent(output, streamEvent{Type: "status", Status: "fallback", Stage: "FALLBACK", Result: map[string]any{"from": model, "model": backupModel, "providerId": backup.ProviderID}})
	backupWindow, _ := s.ContextWindow(ctx, backup.ProviderID, backupModel)
	backupPlan := newContextPlan(backupModel, backupWindow)
	if input.ContextWindow > 0 {
		backupPlan = chosenContextPlan(backupModel, min(input.ContextWindow, backupWindow))
	}
	ctx = withContextPlan(ctx, backupPlan)
	messages, err = fitBackupHistory(messages, backupPlan, input.Reasoning)
	if err != nil {
		return err
	}
	providerID, model = backup.ProviderID, backupModel
	return attempt(backupURL, backupKey, backupModel, backup.ProviderID, output, func(err error) error {
		safe := deferredRedact(err)
		if safe == nil || !strings.Contains(safe.Error(), backupKey) {
			return safe
		}
		return errors.New(redact(safe.Error(), backupKey))
	})
}

// A smaller backup must receive the latest question intact. Remove old
// history before rejecting a request which cannot fit the new window.
func fitBackupHistory(messages []map[string]string, plan contextPlan, deep bool) ([]map[string]string, error) {
	if len(messages) < 2 {
		return messages, nil
	}
	out := make([]map[string]string, 0, len(messages))
	prefix := messages[0]["content"]
	if full := systemPrompt(deep); strings.HasPrefix(prefix, full) {
		prefix = boundedSystemPrompt(deep, plan.budget().SystemChars) + strings.TrimPrefix(prefix, full)
	}
	out = append(out, map[string]string{"role": "system", "content": prefix})
	left := plan.working - estimateTokens(prefix) - 4
	start := len(messages)
	for start > 1 {
		m := messages[start-1]
		left -= estimateTokens(m["content"]) + 4
		if left < 0 {
			break
		}
		start--
	}
	if start == len(messages) {
		return nil, ErrProviderContext
	}
	return append(out, messages[start:]...), nil
}

// requiresMCPTool recognizes an explicit request to operate on a managed
// resource. It is intentionally conservative: page context answers ordinary
// status questions without opening a tool loop, while potentially mutating
// requests and direct inspection requests retain the server-owned MCP path.
// Authorization, confirmation and tool validation remain enforced by MCP; the
// classifier only selects the provider protocol and bounded context shape.
func requiresMCPTool(input ChatRequest, tools []MCPTool) bool {
	if len(tools) == 0 || len(input.Messages) == 0 {
		return false
	}
	message := strings.ToLower(strings.TrimSpace(input.Messages[len(input.Messages)-1].Content))
	if message == "" {
		return false
	}
	for _, tool := range tools {
		name := strings.ToLower(tool.Name)
		if strings.Contains(message, "must call "+name) || strings.Contains(message, "必须调用 "+name) {
			return true
		}
	}
	for _, marker := range []string{
		"restart", "install", "uninstall", "delete", "restore", "deploy", "start ", "stop ", "run ", "execute", "check", "check cpu", "check disk", "read file", "list files",
		"重启", "安装", "卸载", "删除", "恢复", "部署", "启动", "停止", "执行", "运行命令", "读取文件", "列出文件", "检查cpu", "检查 cpu", "检查磁盘", "接管范围", "面板能力", "接管服务器平台",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// A request that explicitly names one available read-only tool only needs
// that tool's schema. Sending the entire host tool catalog to a provider can
// exceed gateway limits and makes the intended tool ambiguous. Mutating tools
// retain the full confirmation-gated path.
func selectNamedReadOnlyTool(input ChatRequest, tools []MCPTool) []MCPTool {
	if len(input.Messages) == 0 {
		return tools
	}
	prompt := strings.ToLower(input.Messages[len(input.Messages)-1].Content)
	var named *MCPTool
	for i := range tools {
		name := strings.ToLower(tools[i].Name)
		if !strings.Contains(prompt, name) {
			continue
		}
		if !tools[i].ReadOnly {
			return tools
		}
		if !strings.Contains(prompt, "必须调用 "+name) && !strings.Contains(prompt, "must call "+name) {
			return tools
		}
		if named != nil {
			return tools
		}
		named = &tools[i]
	}
	if named == nil {
		return tools
	}
	return []MCPTool{*named}
}

func (s *Service) validateConversationHost(ctx context.Context, userID, conversationID, hostID string) error {
	conversation, err := s.GetConversation(ctx, userID, conversationID)
	if err != nil {
		return err
	}
	if conversation.DefaultHostID != "" && strings.TrimSpace(conversation.DefaultHostID) != strings.TrimSpace(hostID) {
		return ErrConversationHostMismatch
	}
	return nil
}

func (s *Service) availableTools(ctx context.Context, userID string, input ChatRequest) []MCPTool {
	if s == nil {
		return nil
	}
	var tools []MCPTool
	if s.mcp.ToolsFor != nil {
		tools = s.mcp.ToolsFor(ctx, userID, input.UserRole, input.HostID, input.ContextType)
	} else if s.mcp.Tools != nil {
		tools = s.mcp.Tools(ctx)
	}
	filtered := make([]MCPTool, 0, len(tools))
	for _, tool := range tools {
		status := strings.ToUpper(strings.TrimSpace(tool.Status))
		if status != "" && status != "AVAILABLE" {
			continue
		}
		// Fleet, host metric and task reads are served by the panel-owned
		// tools (which accept an explicit hostId); offering both copies only
		// inflates the provider payload and makes tool choice ambiguous.
		if s.local != nil && (strings.HasPrefix(tool.Name, "host.") || strings.HasPrefix(tool.Name, "monitor.") || strings.HasPrefix(tool.Name, "task.")) {
			continue
		}
		filtered = append(filtered, tool)
	}
	s.rememberToolKinds(filtered)
	return filtered
}

func (s *Service) emitStatus(ctx context.Context, output io.Writer, started time.Time, status string) error {
	elapsed := time.Since(started).Milliseconds()
	if elapsed < 0 {
		elapsed = 0
	}
	event := TraceEvent{RequestID: requestID(ctx), Stage: status, ElapsedMS: elapsed}
	if s != nil && s.cfg.Trace != nil {
		s.cfg.Trace(ctx, event)
	}
	if status == "completed" && s != nil {
		s.runEndHooks(ctx, output)
	}
	return writeEvent(output, streamEvent{Type: "status", Status: status, Stage: strings.ToUpper(status), RequestID: event.RequestID, ElapsedMS: event.ElapsedMS})
}

func replayCompletedResponse(ctx context.Context, output io.Writer, started time.Time, content string) error {
	if strings.TrimSpace(content) == "" {
		return ErrUnavailable
	}
	if err := writeEvent(output, streamEvent{Type: "delta", Content: content}); err != nil {
		return err
	}
	if err := writeEvent(output, streamEvent{Type: "status", Status: "completed", Stage: "COMPLETED", ElapsedMS: time.Since(started).Milliseconds()}); err != nil {
		return err
	}
	if err := writeEvent(output, streamEvent{Type: "status", Status: "done", Stage: "DONE", ElapsedMS: time.Since(started).Milliseconds()}); err != nil {
		return err
	}
	return writeEvent(output, streamEvent{Type: "done"})
}

func (s *Service) streamWithoutMCP(ctx context.Context, userID string, input ChatRequest, baseURL, apiKey, model, providerID string, messages []map[string]string, output io.Writer, started time.Time, redact func(error) error) error {
	if stop, err := s.checkTurnBudget(ctx, userID, input, output, 0, ""); err != nil {
		return err
	} else if stop {
		if err := s.persistAssistant(ctx, userID, input, model, providerID, budgetStopText, started); err != nil {
			return err
		}
		return replayCompletedResponse(ctx, output, started, budgetStopText)
	}
	if err := s.emitStatus(ctx, output, started, "provider_request"); err != nil {
		return err
	}
	return s.streamPlainAnswer(ctx, userID, input, baseURL, apiKey, model, providerID, providerMessagesWithImages(messages, input), output, started, redact)
}

func (s *Service) streamPlainAnswer(ctx context.Context, userID string, input ChatRequest, baseURL, apiKey, model, providerID string, messages []map[string]any, output io.Writer, started time.Time, redact func(error) error) error {
	payload := map[string]any{"model": model, "stream": true, "messages": messages}
	applyChatPayload(payload, model, input.Mode)
	if err := s.applyReasoningEffort(ctx, payload, input, providerID, model); err != nil {
		return err
	}
	usageKey := reasoningCapabilityKey(providerID, model, baseURL, apiKey)
	s.addUsageOption(payload, usageKey)
	endpoint, err := providerEndpoint(baseURL, s.cfg.AllowHTTP, s.cfg.AllowPrivate)
	if err != nil {
		return redact(err)
	}
	client := s.providerClientFor(baseURL)
	if plainMessages, ok := payload["messages"].([]map[string]any); ok {
		if err := contextEvent(output, newRunContext(contextPlanFrom(ctx, model), userID, 0), contextPlanFrom(ctx, model).estimate(plainMessages)); err != nil {
			return err
		}
	}
	if err := s.emitStatus(ctx, output, started, "provider_connect"); err != nil {
		return err
	}
	var assistant strings.Builder
	firstToken := false
	onFirstToken := func() {
		if !firstToken {
			firstToken = true
			_ = s.emitStatus(ctx, output, started, "first_delta")
			s.emitProviderTrace(ctx, started, "provider_first_token")
		}
	}
	transient := 0
	// Before anything is shown, a backup model answers instead of waiting
	// (Stream's fallback); a plain answer has nothing to carry over.
	pause := providerPauseState{disabled: fallbackReserved(ctx)}
	for attempt := 0; ; attempt++ {
		body, marshalErr := json.Marshal(payload)
		if marshalErr != nil {
			return redact(marshalErr)
		}
		request, requestErr := http.NewRequestWithContext(s.providerTraceContext(ctx, started), http.MethodPost, endpoint, bytes.NewReader(body))
		if requestErr != nil {
			return redact(requestErr)
		}
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "text/event-stream")
		s.traceProviderPayload(ctx, started, body, payload["tools"])
		response, err := meterFrom(ctx).do(client, request, len(body))
		if err != nil {
			err = normalizeProviderRequestError(ctx, request, err)
		}
		if err != nil {
			s.emitProviderTrace(ctx, started, "provider_transport_failed")
			// Nothing was answered: asking again is safe, even when the
			// request reached the provider.
			if retryErr := s.providerRetry(ctx, output, started, &transient, &pause, "connection", nil, err, redact(classifyProviderTransportFailure(err))); retryErr != nil {
				return retryErr
			}
			continue
		}
		if retryWithoutUsage(response, payload, attempt) {
			s.rejectUsageOption(usageKey)
			continue
		}
		bodyReader := &firstByteReader{Reader: meteredBody(ctx, response.Body, response.Header.Get("Content-Type")), OnByte: func() { _ = s.emitStatus(ctx, output, started, "provider_first_byte") }}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			detail, _ := io.ReadAll(io.LimitReader(bodyReader, 8192))
			response.Body.Close()
			s.emitProviderTrace(ctx, started, "provider_http_"+strconv.Itoa(response.StatusCode))
			final := redact(classifyProviderFailure(response.StatusCode, string(detail)))
			if transientProviderStatus(response.StatusCode, string(detail)) {
				if retryErr := s.providerRetry(ctx, output, started, &transient, &pause, "http "+strconv.Itoa(response.StatusCode), response.Header, ErrProviderUnavailable, final); retryErr != nil {
					return retryErr
				}
				continue
			}
			if contextTooLong(string(detail)) {
				return ErrProviderContext
			}
			return final
		}
		var part strings.Builder
		var streamErr error
		if strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
			streamErr = consumeSSEStream(bodyReader, output, &part, onFirstToken, func() { _ = s.emitStatus(ctx, output, started, "reasoning") })
		} else {
			streamErr = consumeJSONWithCallback(bodyReader, output, &part, onFirstToken)
		}
		response.Body.Close()
		assistant.WriteString(part.String())
		if errors.Is(streamErr, errIncompleteAnswer) {
			s.persistPartial(ctx, userID, input, model, providerID, assistant.String())
			return streamErr
		}
		if streamErr == nil {
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		failure, typed := streamFailure(streamErr)
		if !streamDropped(streamErr) && !typed {
			return redact(classifyProviderTransportFailure(streamErr))
		}
		if typed && failure.kind != "transient" {
			return failure.public()
		}
		if stop, err := s.checkTurnBudget(ctx, userID, input, output, attempt+1, assistant.String()); err != nil {
			return err
		} else if stop {
			assistant.WriteString(budgetStopText)
			if err := writeEvent(output, streamEvent{Type: "delta", Content: budgetStopText}); err != nil {
				return err
			}
			break
		}
		// The answer broke off: what arrived stays on screen, and the model
		// is asked to go on from there.
		if strings.TrimSpace(part.String()) != "" {
			messages, _ := payload["messages"].([]map[string]any)
			payload["messages"] = append(messages, map[string]any{"role": "assistant", "content": part.String()}, map[string]any{"role": "user", "content": streamResumeNote})
		}
		if retryErr := s.providerRetry(ctx, output, started, &transient, &pause, "stream", nil, ErrProviderUnavailable, ErrProviderUnavailable); retryErr != nil {
			return retryErr
		}
	}
	if assistant.Len() == 0 {
		return ErrEmptyAnswer
	}
	if err := s.persistAssistant(ctx, userID, input, model, providerID, assistant.String(), started); err != nil {
		return err
	}
	if err := s.emitStatus(ctx, output, started, "completed"); err != nil {
		return err
	}
	if err := s.emitStatus(ctx, output, started, "done"); err != nil {
		return err
	}
	s.emitUsage(ctx, output)
	if err := writeEvent(output, streamEvent{Type: "done"}); err != nil {
		return err
	}
	return nil
}

type providerToolCall struct {
	ID        string
	Name      string
	Arguments map[string]any
}
