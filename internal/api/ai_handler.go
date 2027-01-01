package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
	aiservice "github.com/dapenginfo/server-panel-v4/internal/service/ai"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type AIHandler struct {
	service *aiservice.Service
	ops     *aiops.Service
}

func NewAIHandler(service *aiservice.Service, ops ...*aiops.Service) *AIHandler {
	var operationService *aiops.Service
	if len(ops) > 0 {
		operationService = ops[0]
	}
	return &AIHandler{service: service, ops: operationService}
}

func RegisterAIRoutes(group *gin.RouterGroup, handler *AIHandler) {
	group.GET(generated.GinPath("ai.providers"), handler.Providers)
	group.POST(generated.GinPath("ai.provider.create"), handler.SaveProvider)
	group.PATCH(generated.GinPath("ai.provider.update"), handler.SaveProvider)
	group.DELETE(generated.GinPath("ai.provider.delete"), handler.DeleteProvider)
	group.POST(generated.GinPath("ai.provider.test"), handler.TestProvider)
	group.GET(generated.GinPath("ai.conversations"), handler.Conversations)
	group.POST(generated.GinPath("ai.conversation.create"), handler.CreateConversation)
	group.GET(generated.GinPath("ai.conversation.detail"), handler.Conversation)
	group.PATCH(generated.GinPath("ai.conversation.update"), handler.UpdateConversation)
	group.DELETE(generated.GinPath("ai.conversation.delete"), handler.DeleteConversation)
	group.GET(generated.GinPath("ai.conversation.compression"), handler.Compression)
	group.POST(generated.GinPath("ai.conversation.compress"), handler.Compression)
	group.POST(generated.GinPath("ai.reasoning.translate"), handler.TranslateReasoning)
	group.POST(generated.GinPath("ai.code.complete"), handler.CompleteCode)
	group.GET(generated.GinPath("ai.conversation.ratings"), handler.Ratings)
	group.GET(generated.GinPath("ai.conversation.usage"), handler.Usage)
	group.POST(generated.GinPath("ai.conversation.rate"), handler.Rate)
	group.GET(generated.GinPath("ai.ratings.stats"), handler.RatingStats)
	group.GET(generated.GinPath("ai.memory.list"), handler.Memory)
	group.DELETE(generated.GinPath("ai.memory.delete"), handler.DeleteMemory)
	group.POST(generated.GinPath("ai.chat"), handler.Chat)
	group.POST(generated.GinPath("ai.diagnostic"), handler.Diagnostic)
	group.GET(generated.GinPath("ai.provider.capability"), handler.Capability)
	group.POST(generated.GinPath("ai.provider.capability.test"), handler.TestCapability)
	group.GET(generated.GinPath("ai.provider.reasoning"), handler.ReasoningCapability)
	group.POST(generated.GinPath("ai.provider.reasoning.test"), handler.TestReasoningCapability)
	group.GET(generated.GinPath("ai.provider.capability.override"), handler.CapabilityOverride)
	group.POST(generated.GinPath("ai.provider.capability.override.save"), handler.CapabilityOverride)
	group.DELETE(generated.GinPath("ai.provider.capability.override.delete"), handler.CapabilityOverride)
	group.POST(generated.GinPath("ai.ops.plan"), handler.PlanOps)
	group.GET(generated.GinPath("ai.ops.detail"), handler.OpsDetail)
	group.POST(generated.GinPath("ai.ops.execute"), handler.ExecuteOps)
	group.POST(generated.GinPath("ai.ops.observe"), handler.ObserveOps)
	group.POST(generated.GinPath("ai.ops.cancel"), handler.CancelOps)
	group.GET(generated.GinPath("ai.provider.models"), handler.ProviderModels)
	group.POST(generated.GinPath("ai.memory.create"), handler.CreateMemory)
	group.POST(generated.GinPath("ai.action.confirm"), handler.ConfirmAction)
	group.POST(generated.GinPath("ai.action.reject"), handler.RejectAction)
	group.POST(generated.GinPath("ai.action.retry"), handler.RetryAction)
	group.GET(generated.GinPath("ai.runs"), handler.Runs)
	group.GET(generated.GinPath("ai.run.events"), handler.RunEvents)
	group.GET(generated.GinPath("ai.client.exec"), handler.ClientExec)
	group.GET(generated.GinPath("ai.client.devices"), handler.ClientDevices)
	group.POST(generated.GinPath("ai.run.cancel"), handler.CancelRun)
	registerAIInterjectRoutes(group, handler)
	group.GET(generated.GinPath("ai.run.history"), handler.RunHistory)
	group.GET(generated.GinPath("ai.run.detail"), handler.RunDetail)
	group.POST(generated.GinPath("ai.run.pause"), handler.PauseRun)
	group.POST(generated.GinPath("ai.run.resume"), handler.ResumeRun)
	group.POST(generated.GinPath("ai.run.retry_now"), handler.RetryProviderNow)
	group.POST(generated.GinPath("ai.undo"), handler.Undo)
	group.GET(generated.GinPath("ai.changes.list"), handler.ChangeList)
	group.POST(generated.GinPath("ai.changes.undo"), handler.UndoChange)
}

func (h *AIHandler) PlanOps(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.ops == nil {
		if h.ops == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI Ops service unavailable"})
		}
		return
	}
	var input aiops.PlanInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid AI Ops plan"})
		return
	}
	plan, err := h.ops.Plan(c.Request.Context(), actor, input)
	if err != nil {
		writeAIOpsError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "plan": plan})
}

func (h *AIHandler) OpsDetail(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.ops == nil {
		if h.ops == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI Ops service unavailable"})
		}
		return
	}
	plan, err := h.ops.Get(c.Request.Context(), actor, c.Param("planId"))
	if err != nil {
		writeAIOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan})
}

func (h *AIHandler) ExecuteOps(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.ops == nil {
		if h.ops == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI Ops service unavailable"})
		}
		return
	}
	var input struct {
		ConfirmationToken string `json:"confirmationToken"`
	}
	if err := c.ShouldBindJSON(&input); err != nil && c.Request.ContentLength != 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid AI Ops confirmation"})
		return
	}
	plan, err := h.ops.Execute(c.Request.Context(), actor, c.Param("planId"), input.ConfirmationToken)
	if err != nil {
		writeAIOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan})
}

func (h *AIHandler) ObserveOps(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.ops == nil {
		if h.ops == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI Ops service unavailable"})
		}
		return
	}
	plan, err := h.ops.Observe(c.Request.Context(), actor, c.Param("planId"))
	if err != nil {
		writeAIOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan})
}

func (h *AIHandler) CancelOps(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.ops == nil {
		if h.ops == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI Ops service unavailable"})
		}
		return
	}
	plan, err := h.ops.Cancel(c.Request.Context(), actor, c.Param("planId"))
	if err != nil {
		writeAIOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan})
}

func (h *AIHandler) Providers(c *gin.Context) {
	providers, managed, err := h.service.Providers(c.Request.Context())
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "providers": providers, "managed": managed})
}

func (h *AIHandler) SaveProvider(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) {
		return
	}
	var input core.ProviderInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid AI provider request"})
		return
	}
	provider, err := h.service.SaveProvider(c.Request.Context(), actor, c.Param("providerId"), input)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "provider": provider})
}

func (h *AIHandler) DeleteProvider(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) {
		return
	}
	if err := h.service.DeleteProvider(c.Request.Context(), actor, c.Param("providerId")); err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIHandler) TestProvider(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) {
		return
	}
	var input generated.V8AITestCapability
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid AI provider test request"})
			return
		}
	}
	// The named model is the one probed: a gateway serves many with one key.
	if err := h.service.TestProvider(c.Request.Context(), actor, c.Param("providerId"), input.Model); err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "status": "ok", "model": input.Model})
}

func (h *AIHandler) Conversations(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	// ?q= searches titles and the questions and answers inside.
	if query := strings.TrimSpace(c.Query("q")); query != "" {
		found, err := h.service.SearchConversations(c.Request.Context(), actor, query, queryIntValue(c.Query("limit"), 30))
		if err != nil {
			writeAIServiceError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "conversations": found, "total": len(found)})
		return
	}
	items, total, err := h.service.ListConversations(c.Request.Context(), actor, queryIntValue(c.Query("limit"), 50), queryIntValue(c.Query("offset"), 0))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "conversations": items, "total": total})
}

func (h *AIHandler) CreateConversation(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		Title  string `json:"title"`
		HostID string `json:"hostId"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid AI conversation request"})
		return
	}
	conversation, err := h.service.CreateConversation(c.Request.Context(), actor, input.Title, input.HostID)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "conversation": conversation})
}

func (h *AIHandler) Conversation(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	conversation, messages, err := h.service.GetConversation(c.Request.Context(), actor, c.Param("conversationId"))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "conversation": conversation, "messages": messages})
}

func (h *AIHandler) UpdateConversation(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		Title  string  `json:"title"`
		HostID *string `json:"hostId"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid AI conversation request"})
		return
	}
	conversation, err := h.service.PatchConversation(c.Request.Context(), actor, c.Param("conversationId"), input.Title, input.HostID)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "conversation": conversation})
}

func (h *AIHandler) DeleteConversation(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if err := h.service.DeleteConversation(c.Request.Context(), actor, c.Param("conversationId")); err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// Compression reports (GET) or runs (POST) context compression for one of
// the caller's conversations.
// Ratings is the caller's ratings of the answers in one conversation.
func (h *AIHandler) Ratings(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	ratings, err := h.service.AnswerRatings(c.Request.Context(), actor, c.Param("conversationId"))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "ratings": ratings})
}

// Usage is what each model spent on one of the caller's conversations.
func (h *AIHandler) Usage(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	usage, err := h.service.ConversationUsage(c.Request.Context(), actor, c.Param("conversationId"))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "usage": usage})
}

// Rate marks one of the caller's answers helpful or not.
func (h *AIHandler) Rate(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		MessageID string `json:"messageId"`
		RequestID string `json:"requestId"`
		Rating    string `json:"rating"`
		Note      string `json:"note"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid rating"})
		return
	}
	rating, err := h.service.RateAnswer(c.Request.Context(), actor, c.Param("conversationId"), input.MessageID, input.RequestID, strings.TrimSpace(input.Rating), input.Note)
	if errors.Is(err, core.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "rating must be up, down or empty, for an answer"})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "rating": rating})
}

// RatingStats sums the caller's ratings over ?days= (30 by default).
func (h *AIHandler) RatingStats(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	days, _ := strconv.Atoi(c.Query("days"))
	stats, err := h.service.AnswerRatingStats(c.Request.Context(), actor, days)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "stats": stats})
}

func (h *AIHandler) Compression(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	// A compression may name the model to write the summary (the one the
	// conversation is switching to); the body is optional.
	var input struct {
		ProviderID string `json:"providerId"`
		Model      string `json:"model"`
	}
	if c.Request.Method == http.MethodPost && c.Request.ContentLength != 0 {
		_ = c.ShouldBindJSON(&input)
	}
	stats, err := h.service.ConversationCompression(c.Request.Context(), actor, c.Param("conversationId"), c.Request.Method == http.MethodPost, strings.TrimSpace(input.ProviderID), strings.TrimSpace(input.Model))
	if errors.Is(err, core.ErrNothingToCompress) || errors.Is(err, core.ErrEmptyAnswer) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "compression": stats})
}

// TranslateReasoning returns a model's reasoning in Simplified Chinese. The
// reasoning is sent back by the browser that showed it; nothing is stored.
func (h *AIHandler) TranslateReasoning(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		Text       string `json:"text"`
		ProviderID string `json:"providerId"`
		Model      string `json:"model"`
	}
	if c.ShouldBindJSON(&input) != nil || strings.TrimSpace(input.Text) == "" || len(input.Text) > 64<<10 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	text, err := h.service.TranslateReasoning(c.Request.Context(), actor, strings.TrimSpace(input.ProviderID), strings.TrimSpace(input.Model), input.Text)
	if errors.Is(err, core.ErrNothingToTranslate) || errors.Is(err, core.ErrEmptyAnswer) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "text": text})
}

// CompleteCode is the code editor's inline suggestion at the cursor: the
// light model continues the code; the text around the cursor is not stored.
func (h *AIHandler) CompleteCode(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8AICodeCompleteInput
	if c.ShouldBindJSON(&input) != nil || len(input.Before) > 64<<10 || len(input.After) > 32<<10 || len(input.Path) > 1024 || len(input.Language) > 40 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	text, err := h.service.CompleteCode(c.Request.Context(), actor, input.Path, input.Language, input.Before, input.After)
	if errors.Is(err, core.ErrNothingToComplete) {
		c.JSON(http.StatusOK, gin.H{"success": true, "text": ""})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "text": text})
}

func (h *AIHandler) Memory(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.ListMemory(c.Request.Context(), actor, c.Query("hostId"), queryIntValue(c.Query("limit"), 20))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	memories := make([]gin.H, 0, len(items))
	for _, item := range items {
		// Keep the UI useful without exposing internal IDs, ranking or raw JSON.
		memories = append(memories, gin.H{"id": item.ID, "type": item.Type, "scope": item.Scope, "source": item.Source, "hostId": item.HostID, "projectId": item.ProjectID, "taskId": item.TaskID, "key": item.Key, "value": item.Value, "updatedAt": item.UpdatedAt})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "memories": memories, "total": len(memories)})
}

func (h *AIHandler) DeleteMemory(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if err := h.service.DeleteMemory(c.Request.Context(), actor, c.Param("memoryId")); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "code": "AI_MEMORY_NOT_FOUND", "message": "AI memory not found"})
			return
		}
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIHandler) Chat(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input core.ChatRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid AI request"})
		return
	}
	requestID := strings.TrimSpace(c.GetHeader("X-Request-ID"))
	if value, exists := c.Get("X-Request-ID"); exists && requestID == "" {
		requestID, _ = value.(string)
	}
	if requestID == "" {
		// Keep trace correlation intact even when this handler is mounted outside
		// the standard Gateway middleware in a test or embedded deployment.
		requestID = uuid.NewString()
	}
	c.Header("X-Request-ID", requestID)
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("Connection", "keep-alive")
	// nginx would otherwise buffer the keep-alive pings of a long tool turn.
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
	if strings.TrimSpace(input.RequestID) == "" {
		input.RequestID = requestID
	}
	streamContext := core.WithRequestID(c.Request.Context(), input.RequestID)
	// The turn runs on the panel from here on: this connection only watches
	// it, and a dropped connection can attach again and read on.
	run, err := h.service.StartChat(streamContext, actor, input, func(err error) []byte { return aiErrorFrame(input.RequestID, err) })
	switch {
	case err == nil:
		_ = run.Pump(c.Request.Context(), c.Writer, 0)
	case errors.Is(err, aiservice.ErrRunsUnsupported):
		if err := h.service.Chat(streamContext, actor, input, c.Writer); err != nil {
			_, _ = c.Writer.Write(aiErrorFrame(requestID, err))
		}
	default:
		_, _ = c.Writer.Write(aiErrorFrame(input.RequestID, err))
	}
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
}

func aiErrorFrame(requestID string, err error) []byte {
	encoded, _ := json.Marshal(map[string]any{"type": "error", "status": "failed", "requestId": requestID, "code": aiErrorCode(err), "message": aiErrorMessage(err)})
	return []byte("data: " + string(encoded) + "\n\n")
}

// Runs lists the actor's unfinished turns, so a reloaded page can attach.
func (h *AIHandler) Runs(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	runs, err := h.service.ActiveRuns(actor, c.Query("conversationId"))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "runs": runs})
}

// RunEvents attaches to a turn and reads on from the last event seen.
func (h *AIHandler) RunEvents(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	run, err := h.service.FindRun(actor, c.Param("runId"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "这次处理已结束"})
		return
	}
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
	from, _ := strconv.Atoi(c.Query("from"))
	_ = run.Pump(c.Request.Context(), c.Writer, from)
}

// CancelRun stops a turn, including the command it is waiting for.
func (h *AIHandler) CancelRun(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if err := h.service.CancelRun(actor, c.Param("runId")); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "这次处理已结束"})
		return
	}
	run, err := h.service.FindRun(actor, c.Param("runId"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "run state unavailable"})
		return
	}
	waitCtx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	if err = run.Wait(waitCtx); err != nil {
		c.JSON(http.StatusAccepted, gin.H{"success": true, "stopped": false})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "stopped": true})
}

// Undo restores a file the assistant changed.
func (h *AIHandler) Undo(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		HostID         string `json:"hostId"`
		Path           string `json:"path"`
		Backup         string `json:"backup"`
		Remove         bool   `json:"remove"`
		ConversationID string `json:"conversationId"`
		Note           string `json:"note"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.HostID) == "" || strings.TrimSpace(input.Path) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid AI request"})
		return
	}
	arguments := map[string]any{"hostId": input.HostID, "path": input.Path}
	if input.Backup != "" {
		arguments["backup"] = input.Backup
	}
	if input.Remove {
		arguments["remove"] = true
	}
	result, err := h.service.UndoChange(c.Request.Context(), actor, input.HostID, arguments)
	if err != nil {
		switch {
		case errors.Is(err, hosts.ErrDenied), errors.Is(err, core.ErrUnavailable):
			writeAIServiceError(c, err)
		case errors.Is(err, core.ErrChangeNotFound):
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "找不到这次 AI 修改"})
		case errors.Is(err, core.ErrChangeUndone):
			c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这次修改已经撤销过了"})
		case errors.Is(err, core.ErrChangeNotUndoable):
			c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这次修改不能撤销"})
		default:
			c.JSON(http.StatusOK, gin.H{"success": false, "message": aiToolFailure(err)})
		}
		return
	}
	_ = h.service.RecordUndone(c.Request.Context(), actor, input.ConversationID, input.HostID, input.Note)
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func aiToolFailure(err error) string {
	message := strings.TrimSpace(err.Error())
	if len(message) > 300 {
		message = strings.ToValidUTF8(message[:300], "")
	}
	return message
}

func (h *AIHandler) Diagnostic(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8AIDiagnosticRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid AI diagnostic request"})
		return
	}
	result, err := h.service.Diagnose(c.Request.Context(), actor, aiservice.DiagnosticRequest{
		Kind: input.Kind, ProviderID: input.ProviderID, Model: input.Model, HostID: input.HostID,
		Service: input.Service, Question: input.Question, Reasoning: input.Reasoning,
	})
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "kind": result.Kind, "hostId": result.HostID, "readOnly": result.ReadOnly, "report": result.Report})
}

func (h *AIHandler) Capability(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	report, known, err := h.service.Capability(c.Request.Context(), c.Param("providerId"), c.Query("model"))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "known": known, "capabilities": report})
}

func (h *AIHandler) TestCapability(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) {
		return
	}
	model := strings.TrimSpace(c.Query("model"))
	if c.Request.ContentLength != 0 {
		var input struct {
			Model string `json:"model"`
		}
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid capability request"})
			return
		}
		if input.Model != "" {
			model = input.Model
		}
	}
	report, err := h.service.TestCapabilitiesForActor(c.Request.Context(), actor, c.Param("providerId"), model)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "known": true, "capabilities": report})
}

func (h *AIHandler) CapabilityOverride(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) {
		return
	}
	providerID := c.Param("providerId")
	model := strings.TrimSpace(c.Query("model"))
	if c.Request.Method == http.MethodPost {
		var input struct {
			Model                 string `json:"model"`
			SupportsToolsOverride bool   `json:"supportsToolsOverride"`
			Reason                string `json:"reason"`
			ExpiresInHours        int    `json:"expiresInHours"`
		}
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid capability override request"})
			return
		}
		if input.ExpiresInHours <= 0 {
			input.ExpiresInHours = 24
		}
		override, err := h.service.CreateProviderCapabilityOverride(c.Request.Context(), actor, providerID, input.Model, input.SupportsToolsOverride, input.Reason, time.Duration(input.ExpiresInHours)*time.Hour)
		if err != nil {
			writeAIServiceError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "override": override})
		return
	}
	if model == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "model required"})
		return
	}
	if c.Request.Method == http.MethodDelete {
		if err := h.service.DeleteProviderCapabilityOverride(c.Request.Context(), actor, providerID, model); err != nil {
			writeAIServiceError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	}
	override, found, err := h.service.ProviderCapabilityOverride(c.Request.Context(), actor, providerID, model)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	if !found {
		c.JSON(http.StatusOK, gin.H{"success": true, "override": nil})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "override": override})
}

func queryIntValue(value string, fallback int) int {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return fallback
	}
	if parsed > 200 {
		return 200
	}
	return parsed
}

func writeAIEvent(writer http.ResponseWriter, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = writer.Write([]byte("data: " + string(encoded) + "\n\n"))
	return err
}

func writeAIServiceError(c *gin.Context, err error) {
	attachCause(c, err)
	status := http.StatusInternalServerError
	message := aiErrorMessage(err)
	switch {
	case errors.Is(err, core.ErrInvalid), errors.Is(err, core.ErrReasoningEffortUnavailable):
		status, message = http.StatusBadRequest, aiErrorMessage(err)
	case errors.Is(err, hosts.ErrDenied):
		status, message = http.StatusForbidden, "host access denied"
	case errors.Is(err, core.ErrProviderAuth):
		// The provider refused the panel's key: a failure upstream, not the
		// user's session. 401 here sent pages to sign-in in a loop.
		status, message = http.StatusBadGateway, "AI provider authentication failed"
	case errors.Is(err, core.ErrProviderQuota):
		status, message = http.StatusTooManyRequests, "AI provider quota exceeded"
	case errors.Is(err, core.ErrBudgetExceeded):
		status, message = http.StatusTooManyRequests, aiErrorMessage(err)
	case errors.Is(err, core.ErrHostAIOff):
		status, message = http.StatusForbidden, aiErrorMessage(err)
	case errors.Is(err, core.ErrProviderModel):
		status, message = http.StatusNotFound, "AI provider model unavailable"
	case errors.Is(err, core.ErrProviderTimeout):
		status, message = http.StatusGatewayTimeout, "AI provider request timed out"
	case errors.Is(err, core.ErrNotFound):
		status, message = http.StatusNotFound, "AI conversation not found"
	case errors.Is(err, core.ErrInvalid):
		status, message = http.StatusBadRequest, "AI request is invalid"
	case errors.Is(err, core.ErrDuplicateRequest):
		status, message = http.StatusConflict, "AI request is already in progress"
	case errors.Is(err, core.ErrProviderUnavailable):
		status, message = http.StatusServiceUnavailable, "AI provider is unavailable"
	case errors.Is(err, core.ErrUnavailable):
		status, message = http.StatusServiceUnavailable, "AI service unavailable"
	}
	c.JSON(status, gin.H{"success": false, "code": aiErrorCode(err), "message": message})
}

func writeAIOpsError(c *gin.Context, err error) {
	attachCause(c, err)
	status := http.StatusInternalServerError
	message := "AI Ops operation failed"
	errorCode := "AI_OPS_FAILED"
	switch {
	case errors.Is(err, aiops.ErrNotFound):
		status, message = http.StatusNotFound, "AI Ops plan not found"
		errorCode = "AI_OPS_NOT_FOUND"
	case errors.Is(err, aiops.ErrDenied), errors.Is(err, hosts.ErrDenied), errors.Is(err, mcp.ErrDenied):
		status, message = http.StatusForbidden, "AI Ops access denied"
		errorCode = "AI_OPS_FORBIDDEN"
	case errors.Is(err, mcp.ErrToolMissing):
		status, message = http.StatusNotFound, "AI Ops tool unavailable"
		errorCode = "AI_OPS_TOOL_UNAVAILABLE"
	case errors.Is(err, aiops.ErrTargetRequired), errors.Is(err, aiops.ErrConfirmation), errors.Is(err, aiops.ErrInvalidPlan), errors.Is(err, aiops.ErrInvalidState):
		status, message = http.StatusBadRequest, "AI Ops plan is invalid or needs confirmation"
		errorCode = "AI_OPS_INVALID_PLAN"
	case errors.Is(err, aiops.ErrExpired):
		status, message = http.StatusGone, "AI Ops plan has expired"
		errorCode = "AI_OPS_EXPIRED"
	case errors.Is(err, aiops.ErrReadiness):
		status, message = http.StatusServiceUnavailable, "AI Ops capability is not ready"
		errorCode = "AI_OPS_NOT_READY"
	case errors.Is(err, aiops.ErrTaskAccepted):
		status, message = http.StatusConflict, "task is still running; cancel the task explicitly"
		errorCode = "AI_OPS_TASK_ACCEPTED"
	case errors.Is(err, aiops.ErrVerification):
		status, message = http.StatusBadGateway, "AI Ops verification failed"
		errorCode = "AI_OPS_VERIFY_FAILED"
	case errors.Is(err, mcp.ErrAuditUnavailable):
		status, message = http.StatusServiceUnavailable, "AI Ops audit service unavailable"
		errorCode = "AI_OPS_AUDIT_UNAVAILABLE"
	case errors.Is(err, mcp.ErrInvalidArguments):
		status, message = http.StatusBadRequest, "AI Ops tool arguments are invalid"
		errorCode = "AI_OPS_INVALID_ARGUMENTS"
	case errors.Is(err, mcp.ErrConnectorMissing), errors.Is(err, mcp.ErrConnectorDegraded):
		status, message = http.StatusServiceUnavailable, "AI Ops connector unavailable"
		errorCode = "AI_OPS_CONNECTOR_UNAVAILABLE"
	}
	c.JSON(status, gin.H{"success": false, "message": message, "errorCode": errorCode})
}

func aiErrorMessage(err error) string {
	if err == nil {
		return "AI service unavailable"
	}
	switch {
	case errors.Is(err, core.ErrProviderOutcomeUnknown):
		return "模型响应多次中断，自动重试和等待都没有恢复，请稍后继续"
	case errors.Is(err, core.ErrProviderRetryBudget):
		return "模型服务长时间不可用，已等待并多次自动重试，请稍后继续这个任务"
	case errors.Is(err, hosts.ErrDenied):
		return "host access denied"
	case errors.Is(err, core.ErrProviderAuth):
		return "AI provider authentication failed"
	case errors.Is(err, core.ErrProviderQuota):
		return "AI provider quota exceeded"
	case errors.Is(err, core.ErrProviderContext):
		return "对话内容超出模型的上下文长度，自动精简后仍然过长，请压缩上下文或开一个新对话"
	case errors.Is(err, core.ErrBudgetExceeded):
		return "本月 AI token 预算已用完，请管理员在 AI 助手 → 用量 中调整预算"
	case errors.Is(err, core.ErrHostAIOff):
		return "这台主机已关闭 AI 访问，可由管理员在 AI 助手 → AI 运维中心 → 主机权限 中开启"
	case errors.Is(err, core.ErrRunLimit):
		return "同时运行的对话已经到上限：等其中一个结束或先停止它；管理员可以在系统设置的 AI 页调高"
	case errors.Is(err, core.ErrRunBusy):
		return "这个会话正在处理中，等它结束或先停止"
	case core.IsMessageBlocked(err):
		return err.Error()
	case errors.Is(err, core.ErrProviderModel):
		return "AI provider model unavailable"
	case errors.Is(err, core.ErrProviderTimeout):
		return "AI provider request timed out"
	case errors.Is(err, core.ErrReasoningEffortUnavailable):
		return "所选推理程度尚未通过当前模型检测，请重新检测或选择默认"
	case errors.Is(err, core.ErrInvalid):
		return "AI request is invalid"
	case errors.Is(err, core.ErrDuplicateRequest):
		return "AI request is already in progress"
	case errors.Is(err, core.ErrToolCallCutOff):
		return core.ErrToolCallCutOff.Error()
	case errors.Is(err, core.ErrEmptyAnswer):
		return core.ErrEmptyAnswer.Error()
	case errors.Is(err, core.ErrProviderUnavailable), errors.Is(err, core.ErrUnavailable):
		return "AI provider is unavailable"
	default:
		// Not a configuration problem: the turn itself went wrong. Say which
		// kind of failure it was; the panel log has the full error under the
		// request ID shown next to this message.
		return "AI 回答中断：" + aiTurnFailure(err) + "。可直接重试"
	}
}

// aiTurnFailure names the kind of mid-turn failure in words. The raw error
// is already key-redacted, but it may carry provider response text, so only
// fixed phrases are returned.
func aiTurnFailure(err error) string {
	lower := strings.ToLower(err.Error())
	has := func(words ...string) bool {
		for _, word := range words {
			if strings.Contains(lower, word) {
				return true
			}
		}
		return false
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded) || has("deadline exceeded", "timeout", "timed out", "idle"):
		return "模型长时间没有新输出，等待超时（模型服务繁忙或思考过长）"
	case errors.Is(err, context.Canceled) || has("context canceled"):
		return "请求被取消（页面关闭、网络切换或面板重启）"
	case has("unexpected eof", "connection reset", "broken pipe", "stream error", "internal_error", "http2", "closed network connection", "connection refused", "no such host", "eof"):
		return "与模型服务的连接中途断开（网络波动或模型服务端中断了输出）"
	case has("not valid json", "invalid character", "cannot unmarshal", "decode"):
		return "模型服务返回了无法解析的数据（多见于中转服务异常）"
	case has("unregistered tool", "tool call"):
		return "模型调用了不存在或参数错误的工具"
	case has("no final content", "no content"):
		return "模型没有返回任何内容"
	case has("persist ai", "database", "sql"):
		return "保存回答到面板数据库失败"
	case has("rate limit", "429", "overloaded", "529", "503", "502", "500"):
		return "模型服务暂时过载或返回服务端错误"
	default:
		return "未归类的错误"
	}
}

// aiErrorCode is stable, safe to expose and intentionally contains no
// provider response, endpoint or credential data. The browser can distinguish
// retryable upstream failures from invalid input without parsing a message.
func aiErrorCode(err error) string {
	switch {
	case errors.Is(err, core.ErrProviderOutcomeUnknown):
		return "AI_PROVIDER_OUTCOME_UNKNOWN"
	case errors.Is(err, core.ErrProviderRetryBudget):
		return "AI_PROVIDER_RETRY_BUDGET"
	case errors.Is(err, hosts.ErrDenied):
		return "AI_HOST_ACCESS_DENIED"
	case errors.Is(err, core.ErrProviderAuth):
		return "AI_PROVIDER_AUTH"
	case errors.Is(err, core.ErrProviderQuota):
		return "AI_PROVIDER_QUOTA"
	case errors.Is(err, core.ErrProviderContext):
		return "AI_PROVIDER_CONTEXT"
	case errors.Is(err, core.ErrBudgetExceeded):
		return "AI_BUDGET_EXCEEDED"
	case errors.Is(err, core.ErrHostAIOff):
		return "AI_HOST_DISABLED"
	case errors.Is(err, core.ErrProviderModel):
		return "AI_PROVIDER_MODEL"
	case errors.Is(err, core.ErrProviderTimeout):
		return "AI_PROVIDER_TIMEOUT"
	case errors.Is(err, core.ErrProviderUnavailable):
		return "AI_PROVIDER_UNAVAILABLE"
	case errors.Is(err, core.ErrDuplicateRequest):
		return "AI_DUPLICATE_REQUEST"
	case errors.Is(err, core.ErrReasoningEffortUnavailable):
		return "AI_REASONING_EFFORT_UNAVAILABLE"
	case errors.Is(err, core.ErrInvalid):
		return "AI_INVALID_REQUEST"
	case errors.Is(err, core.ErrUnavailable):
		return "AI_UNAVAILABLE"
	default:
		return "AI_INTERNAL_ERROR"
	}
}

func (h *AIHandler) ProviderModels(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	models, err := h.service.ProviderModels(c.Request.Context(), c.Param("providerId"))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	// Traits tell the chat UI which modes (fast / standard / deep thinking)
	// each model really supports.
	traits := make(map[string]core.ModelTraits, len(models))
	for _, model := range models {
		traits[model] = core.TraitsForModel(model)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "models": models, "traits": traits})
}

func (h *AIHandler) CreateMemory(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8AIMemoryInput
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.Content) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "memory content is required"})
		return
	}
	entry, err := h.service.SaveMemory(c.Request.Context(), actor, input.HostID, input.Key, input.Content)
	if err != nil {
		if errors.Is(err, core.ErrMemorySensitive) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "记忆内容疑似包含密码或密钥，未保存"})
			return
		}
		if errors.Is(err, core.ErrMemoryInvalid) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "记忆内容无效或过长"})
			return
		}
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "memory": gin.H{"id": entry.ID, "key": entry.Key, "value": entry.Value, "scope": entry.Scope, "hostId": entry.HostID}})
}

func (h *AIHandler) ConfirmAction(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	result, err := h.service.ConfirmAction(c.Request.Context(), actor, c.Param("actionToken"))
	if err != nil {
		if errors.Is(err, core.ErrActionNotFound) || errors.Is(err, core.ErrActionDenied) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "该操作不存在、已执行或已过期，请让 AI 重新生成"})
			return
		}
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "action": result})
}

func (h *AIHandler) RejectAction(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		ConversationID string `json:"conversationId"`
		HostID         string `json:"hostId"`
		Note           string `json:"note"`
	}
	_ = c.ShouldBindJSON(&input)
	// A card from a host tool holds no panel action; the note still counts.
	if err := h.service.RejectAction(actor, c.Param("actionToken")); err != nil && !(errors.Is(err, core.ErrActionNotFound) && input.Note != "") {
		writeAIServiceError(c, err)
		return
	}
	_ = h.service.RecordDeclined(c.Request.Context(), actor, input.ConversationID, input.HostID, input.Note)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIHandler) RetryAction(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) {
		return
	}
	var input struct {
		ConversationID string `json:"conversationId"`
		HostID         string `json:"hostId"`
		Title          string `json:"title"`
		Steps          []any  `json:"steps"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || len(input.Steps) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "无效的重试步骤列表"})
		return
	}
	toolName, card, err := h.service.PrepareRetryAction(c.Request.Context(), actor, input.ConversationID, input.HostID, input.Title, input.Steps)
	if err != nil {
		if errors.Is(err, core.ErrActionDenied) {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "仅管理员可发起未完成项重试"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tool": toolName, "card": card})
}

func (h *AIHandler) ReasoningCapability(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	report, err := h.service.ReasoningCapability(c.Request.Context(), c.Param("providerId"), strings.TrimSpace(c.Query("model")))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "capability": report})
}
func (h *AIHandler) TestReasoningCapability(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) {
		return
	}
	var input struct {
		Model string `json:"model"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid reasoning capability request"})
		return
	}
	report, err := h.service.TestReasoningCapabilities(c.Request.Context(), actor, c.Param("providerId"), strings.TrimSpace(input.Model))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "capability": report})
}

// RunHistory lists the actor's recent recorded runs for the task center.
func (h *AIHandler) RunHistory(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	runs, err := h.service.RunHistory(c.Request.Context(), actor, limit)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "runs": runs})
}

// RunDetail is one recorded run with its steps.
func (h *AIHandler) RunDetail(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	run, steps, err := h.service.RunDetail(c.Request.Context(), actor, c.Param("runId"))
	if err != nil {
		writeRunError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "run": run, "steps": steps})
}

// PauseRun stops a run so it can be continued later.
func (h *AIHandler) PauseRun(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if err := h.service.PauseRun(actor, c.Param("runId")); err != nil {
		writeRunError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// RetryProviderNow ends a run's wait for its model service (AG1): it asks
// again at once instead of when the pause ends.
func (h *AIHandler) RetryProviderNow(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	waiting, err := h.service.RetryProviderNow(actor, c.Param("runId"))
	if err != nil {
		writeRunError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "waiting": waiting})
}

// ResumeRun continues a paused or interrupted run under the same id; the
// browser then reads its events as usual.
func (h *AIHandler) ResumeRun(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	runID := c.Param("runId")
	run, err := h.service.ResumeRun(core.WithRequestID(c.Request.Context(), runID), actor, runID, func(err error) []byte { return aiErrorFrame(runID, err) })
	if err != nil {
		writeRunError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "run": run.View()})
}

func writeRunError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, core.ErrRunNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "找不到这次 AI 运行"})
	case errors.Is(err, core.ErrRunNotResumable):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这次 AI 运行已经结束，不能暂停或继续"})
	case errors.Is(err, core.ErrRunLimit):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "同时运行的对话已经到上限：等其中一个结束或先停止它；管理员可以在系统设置的 AI 页调高"})
	case errors.Is(err, core.ErrRunBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这次 AI 运行正在进行，或同时进行的运行太多"})
	default:
		writeAIServiceError(c, err)
	}
}

// ChangeList is the changes the assistant made for this user.
func (h *AIHandler) ChangeList(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	changes, err := h.service.Changes(c.Request.Context(), actor, c.Query("hostId"), limit)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "changes": changes})
}

// UndoChange reverses one recorded change from its stored plan; the browser
// names the change and nothing else.
func (h *AIHandler) UndoChange(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		ConversationID string `json:"conversationId"`
		Note           string `json:"note"`
	}
	_ = c.ShouldBindJSON(&input)
	record, result, err := h.service.UndoRecordedChange(c.Request.Context(), actor, c.Param("changeId"), input.ConversationID, input.Note)
	switch {
	case errors.Is(err, core.ErrChangeNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "找不到这次 AI 修改"})
	case errors.Is(err, core.ErrChangeUndone):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这次修改已经撤销过了"})
	case errors.Is(err, core.ErrChangeNotUndoable):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这次修改不能撤销", "change": record})
	case errors.Is(err, hosts.ErrDenied), errors.Is(err, core.ErrUnavailable):
		writeAIServiceError(c, err)
	case err != nil:
		c.JSON(http.StatusOK, gin.H{"success": false, "message": aiToolFailure(err), "change": record})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true, "change": record, "result": result})
	}
}
