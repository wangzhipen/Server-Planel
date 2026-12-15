package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/aieval"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/mcpserver"
	"github.com/dapenginfo/server-panel-v4/internal/runbook"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	aiservice "github.com/dapenginfo/server-panel-v4/internal/service/ai"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// AIExtraHandler serves the AI usage and budget, automation (alert analysis
// and scheduled inspections), the knowledge base, the streamed diagnostic,
// and MCP access tokens and external MCP servers.
type AIExtraHandler struct {
	Core        *core.Service
	Diagnostics *aiservice.Service
	Automation  *aiauto.Service
	Knowledge   *aiops.KnowledgeStore
	MCPClient   *mcpserver.Client
	// Runbooks runs a runbook's executable steps on a host.
	RunbookRunner *runbook.Runner
	Audit         *audit.Service
	// Hosts answers whether the user may reach a host (AI access per host).
	Hosts aiservice.HostAccess
	// Evals runs model evaluations (plan A8).
	Evals *aieval.Runner
	// FetchDocument reads a public web page for a knowledge import by link.
	FetchDocument func(ctx context.Context, address string) (title, text string, err error)
}

func RegisterAIExtraRoutes(group *gin.RouterGroup, h *AIExtraHandler) {
	group.POST(generated.GinPath("ai.diagnostic.stream"), h.DiagnoseStream)
	group.GET(generated.GinPath("ai.usage"), h.Usage)
	group.PUT(generated.GinPath("ai.budget.update"), h.SaveBudget)
	group.GET(generated.GinPath("ai.automation"), h.AutomationSettings)
	group.PUT(generated.GinPath("ai.automation.update"), h.SaveAutomation)
	group.POST(generated.GinPath("ai.automation.inspect"), h.Inspect)
	group.GET(generated.GinPath("ai.host.access"), h.HostAIAccess)
	group.GET(generated.GinPath("ai.waiting.list"), h.WaitingList)
	group.POST(generated.GinPath("ai.waiting.confirm"), h.WaitingConfirm)
	group.POST(generated.GinPath("ai.waiting.reject"), h.WaitingReject)
	group.POST(generated.GinPath("ai.draft"), h.Draft)
	group.GET(generated.GinPath("ai.host.policy"), h.HostPolicy)
	group.PUT(generated.GinPath("ai.host.policy.update"), h.SaveHostPolicy)
	group.GET(generated.GinPath("ai.fallback"), h.Fallback)
	group.PUT(generated.GinPath("ai.fallback.update"), h.SaveFallback)
	group.GET(generated.GinPath("ai.privacy"), h.Privacy)
	group.PUT(generated.GinPath("ai.privacy.update"), h.SavePrivacy)
	group.GET(generated.GinPath("ai.tasks"), h.ScheduledTasks)
	group.PUT(generated.GinPath("ai.tasks.update"), h.SaveScheduledTasks)
	group.POST(generated.GinPath("ai.task.webhook"), h.RotateTaskWebhook)
	group.POST(generated.GinPath("ai.task.run"), h.RunScheduledTask)
	group.GET(generated.GinPath("ai.runbooks"), h.Runbooks)
	group.PUT(generated.GinPath("ai.runbooks.update"), h.SaveRunbooks)
	group.POST(generated.GinPath("ai.runbook.run"), h.RunRunbook)
	group.GET(generated.GinPath("ai.reports"), h.Reports)
	group.GET(generated.GinPath("ai.report.detail"), h.Report)
	group.DELETE(generated.GinPath("ai.report.delete"), h.DeleteReport)
	group.POST(generated.GinPath("ai.report.feedback"), h.ReportFeedback)
	group.GET(generated.GinPath("ai.project.detail"), h.Project)
	group.GET(generated.GinPath("ai.project.download"), h.ProjectDownload)
	group.GET(generated.GinPath("ai.knowledge"), h.KnowledgeList)
	group.POST(generated.GinPath("ai.knowledge.create"), h.KnowledgeCreate)
	group.POST(generated.GinPath("ai.knowledge.import"), h.KnowledgeImport)
	group.DELETE(generated.GinPath("ai.knowledge.delete"), h.KnowledgeDelete)
	group.POST(generated.GinPath("ai.knowledge.confirm"), h.KnowledgeConfirm)
	group.GET(generated.GinPath("ai.models"), h.Models)
	group.GET(generated.GinPath("ai.traces"), h.Traces)
	group.GET(generated.GinPath("ai.trace.detail"), h.TraceDetail)
	group.PUT(generated.GinPath("ai.models.update"), h.SaveModels)
	group.POST(generated.GinPath("ai.conversation.case"), h.Case)
	group.GET(generated.GinPath("ai.evals"), h.ListEvals)
	group.POST(generated.GinPath("ai.eval.start"), h.StartEval)
	group.GET(generated.GinPath("ai.eval.detail"), h.Eval)
	group.POST(generated.GinPath("ai.compare"), h.Compare)
	group.GET(generated.GinPath("mcp.tokens"), h.Tokens)
	group.POST(generated.GinPath("mcp.token.create"), h.CreateToken)
	group.DELETE(generated.GinPath("mcp.token.delete"), h.DeleteToken)
	group.PATCH(generated.GinPath("mcp.token.update"), h.UpdateToken)
	group.GET(generated.GinPath("mcp.calls"), h.Calls)
	group.GET(generated.GinPath("mcp.approvals"), h.Approvals)
	group.POST(generated.GinPath("mcp.approval.decide"), h.DecideApproval)
	group.GET(generated.GinPath("mcp.servers"), h.Servers)
	group.POST(generated.GinPath("mcp.server.create"), h.SaveServer)
	group.PUT(generated.GinPath("mcp.server.update"), h.SaveServer)
	group.DELETE(generated.GinPath("mcp.server.delete"), h.DeleteServer)
	group.POST(generated.GinPath("mcp.server.test"), h.TestServer)
	registerAIExtensionRoutes(group, h)
}

func (h *AIExtraHandler) admin(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, false
	}
	if h == nil || h.Core == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
		return server.Principal{}, false
	}
	return principal, true
}

func (h *AIExtraHandler) record(c *gin.Context, principal server.Principal, action, target string, err error) {
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, Target: target, Outcome: outcome})
}

func (h *AIExtraHandler) DiagnoseStream(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Diagnostics == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
		return
	}
	var input generated.V8AIDiagnosticRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid AI diagnostic request"})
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
	requestID := strings.TrimSpace(input.RequestId)
	if requestID == "" {
		requestID = uuid.NewString()
	}
	ctx := core.WithRequestID(c.Request.Context(), requestID)
	request := aiservice.DiagnosticRequest{Kind: input.Kind, ProviderID: input.ProviderID, Model: input.Model, HostID: input.HostID, Service: input.Service, Question: input.Question, Reasoning: input.Reasoning, Language: input.Language}
	// Like a chat turn: the connection only watches, and can attach again.
	run, err := h.Diagnostics.StartDiagnostic(ctx, actor, requestID, request, func(err error) []byte { return aiErrorFrame(requestID, err) })
	switch {
	case err == nil:
		_ = run.Pump(c.Request.Context(), c.Writer, 0)
	case errors.Is(err, aiservice.ErrRunsUnsupported):
		if err := h.Diagnostics.DiagnoseStream(ctx, actor, request, c.Writer); err != nil {
			_, _ = c.Writer.Write(aiErrorFrame(requestID, err))
		}
	default:
		_, _ = c.Writer.Write(aiErrorFrame(requestID, err))
	}
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (h *AIExtraHandler) Usage(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	days, _ := strconv.Atoi(c.Query("days"))
	report, err := h.Core.UsageReport(c.Request.Context(), days)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "usage": report})
}

func (h *AIExtraHandler) SaveBudget(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input core.Budget
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "预算参数无效"})
		return
	}
	_, err := h.Core.SetBudget(c.Request.Context(), input)
	h.record(c, principal, "ai.budget.update", strconv.FormatInt(input.MonthlyTokens, 10), err)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	h.Usage(c)
}

func (h *AIExtraHandler) automation(c *gin.Context) (server.Principal, bool) {
	principal, ok := h.admin(c)
	if ok && h.Automation == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI automation unavailable"})
		return principal, false
	}
	return principal, ok
}

func (h *AIExtraHandler) AutomationSettings(c *gin.Context) {
	if _, ok := h.automation(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": h.Automation.Settings(c.Request.Context())})
}

func (h *AIExtraHandler) SaveAutomation(c *gin.Context) {
	principal, ok := h.automation(c)
	if !ok {
		return
	}
	var input struct {
		Settings aiauto.Settings `json:"settings"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "自动化设置无效"})
		return
	}
	settings, err := h.Automation.SaveSettings(c.Request.Context(), input.Settings, principal.ID, principal.Username)
	h.record(c, principal, "ai.automation.update", "automation", err)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": settings})
}

func (h *AIExtraHandler) Inspect(c *gin.Context) {
	principal, ok := h.automation(c)
	if !ok {
		return
	}
	report, err := h.Automation.RunInspection(c.Request.Context(), true)
	h.record(c, principal, "ai.automation.inspect", report.ID, err)
	switch {
	case errors.Is(err, aiauto.ErrNoRunAs), errors.Is(err, aiauto.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case err != nil && report.ID == "":
		writeAIServiceError(c, err)
	default:
		// A failed run is still a stored report the page can show.
		c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
	}
}

func (h *AIExtraHandler) Reports(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	items, err := h.Core.Reports(c.Request.Context(), c.Query("kind"), limit)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "reports": items})
}

func (h *AIExtraHandler) Report(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	item, err := h.Core.Report(c.Request.Context(), c.Param("reportId"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "report not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": item})
}

// ReportFeedback records whether an AI report was useful or wrong.
func (h *AIExtraHandler) ReportFeedback(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		Feedback string `json:"feedback"`
		Note     string `json:"note"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid feedback"})
		return
	}
	report, err := h.Core.SetReportFeedback(c.Request.Context(), c.Param("reportId"), input.Feedback, input.Note, reportJudge(principal.Username, principal.ID))
	h.record(c, principal, "ai.report.feedback", c.Param("reportId")+" "+input.Feedback, err)
	switch {
	case errors.Is(err, core.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "feedback must be useful or wrong"})
	case errors.Is(err, core.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "report not found"})
	case err != nil:
		writeAIServiceError(c, err)
	default:
		c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
	}
}

func (h *AIExtraHandler) DeleteReport(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	err := h.Core.DeleteReport(c.Request.Context(), c.Param("reportId"))
	h.record(c, principal, "ai.report.delete", c.Param("reportId"), err)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// Models lists the configured and tested models every user picks from.
func (h *AIExtraHandler) Models(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	if h == nil || h.Core == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "models": []any{}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "models": h.Core.ModelRoster(c.Request.Context())})
}

func (h *AIExtraHandler) SaveModels(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		Models []core.RosterModel `json:"models"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "模型列表无效"})
		return
	}
	saved, err := h.Core.SetModelRoster(c.Request.Context(), input.Models)
	h.record(c, principal, "ai.models.update", "models", err)
	if errors.Is(err, core.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "最多配置 40 个模型"})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "models": saved})
}

// Case writes one of the caller's conversations up as a process report
// (background, initiation, steps, problems met, what was solved,
// conclusion) and saves it to the reports, the knowledge base, or both.
func (h *AIExtraHandler) Case(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input generated.V8AICaseInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid case request"})
		return
	}
	target := strings.TrimSpace(input.Target)
	if target != "report" && target != "knowledge" && target != "both" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "target must be report, knowledge or both"})
		return
	}
	providerID, model := strings.TrimSpace(input.ProviderID), strings.TrimSpace(input.Model)
	conversationID := c.Param("conversationId")
	result, err := h.Core.BuildCase(c.Request.Context(), principal.ID, conversationID, providerID, model)
	if errors.Is(err, core.ErrCaseTooShort) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		h.record(c, principal, "ai.case.create", conversationID, err)
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "整理报告失败：" + aiErrorMessage(err)})
		return
	}
	response := gin.H{"success": true}
	if target != "knowledge" {
		report, saveErr := h.Core.SaveReport(c.Request.Context(), result.Report)
		if saveErr != nil {
			h.record(c, principal, "ai.case.create", conversationID, saveErr)
			writeAIServiceError(c, saveErr)
			return
		}
		response["report"] = report
	}
	if target != "report" {
		if h.Knowledge == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "knowledge base unavailable"})
			return
		}
		item, addErr := h.Knowledge.Add(result.Problem, result.Solution, result.Analysis)
		if addErr != nil {
			h.record(c, principal, "ai.case.create", conversationID, addErr)
			c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "message": "知识条目未保存：内容为空、过长或包含疑似敏感信息", "report": response["report"]})
			return
		}
		response["knowledgeId"] = item.ID
	}
	h.record(c, principal, "ai.case.create", conversationID, nil)
	c.JSON(http.StatusOK, response)
}

// Project returns one of the caller's projects with its files.
func (h *AIExtraHandler) Project(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Core == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
		return
	}
	item, err := h.Core.Project(c.Request.Context(), actor.ID, c.Param("projectId"), true)
	if errors.Is(err, core.ErrProjectNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "project not found"})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "project": item})
}

// ProjectDownload sends one of the caller's projects as a zip.
func (h *AIExtraHandler) ProjectDownload(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Core == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
		return
	}
	item, err := h.Core.Project(c.Request.Context(), actor.ID, c.Param("projectId"), true)
	if errors.Is(err, core.ErrProjectNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "project not found"})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	for _, file := range item.Files {
		target, err := archive.Create(file.Path)
		if err == nil {
			_, err = target.Write([]byte(file.Content))
		}
		if err != nil {
			writeAIServiceError(c, err)
			return
		}
	}
	if err := archive.Close(); err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": item.Name + ".zip"}))
	c.Data(http.StatusOK, "application/zip", data.Bytes())
}

func (h *AIExtraHandler) KnowledgeList(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	if h == nil || h.Knowledge == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "items": []any{}})
		return
	}
	if query := strings.TrimSpace(c.Query("q")); query != "" {
		c.JSON(http.StatusOK, gin.H{"success": true, "items": h.Knowledge.Search(query, 20)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": h.Knowledge.List(200)})
}

func (h *AIExtraHandler) KnowledgeCreate(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input generated.V8AIKnowledgeInput
	if err := c.ShouldBindJSON(&input); err != nil || h.Knowledge == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "知识条目无效"})
		return
	}
	item, err := h.Knowledge.AddConfirmed(input.Problem, input.Solution, input.Analysis)
	h.record(c, principal, "ai.knowledge.create", item.ID, err)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "内容为空、过长或包含敏感信息"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "item": item})
}

func (h *AIExtraHandler) KnowledgeImport(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input generated.V8AIKnowledgeImportInput
	if err := c.ShouldBindJSON(&input); err != nil || h.Knowledge == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid document payload"})
		return
	}
	title, content, subject := input.Title, input.Content, strings.TrimSpace(input.Title)
	// A link instead of text: the page is read here, its headings become
	// sections like a Markdown document's.
	if address := strings.TrimSpace(input.Url); address != "" && strings.TrimSpace(content) == "" {
		if h.FetchDocument == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "importing from a link is unavailable"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
		pageTitle, text, fetchErr := h.FetchDocument(ctx, address)
		cancel()
		if fetchErr != nil {
			h.record(c, principal, "ai.knowledge.import", address, fetchErr)
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "could not read the page: " + fetchErr.Error()})
			return
		}
		if strings.TrimSpace(title) == "" {
			title = pageTitle
		}
		content, subject = text, address
	}
	// A PDF: its text, one section per page.
	if encoded := strings.TrimSpace(input.PdfBase64); encoded != "" && strings.TrimSpace(content) == "" {
		raw, decodeErr := base64.StdEncoding.DecodeString(encoded)
		if decodeErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "the PDF is not valid base64"})
			return
		}
		text, pdfErr := aiops.PDFToMarkdown(raw)
		if pdfErr != nil {
			h.record(c, principal, "ai.knowledge.import", title, pdfErr)
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "could not read the PDF: " + pdfErr.Error()})
			return
		}
		content = text
	}
	added, skipped, err := h.Knowledge.ImportMarkdown(title, content)
	h.record(c, principal, "ai.knowledge.import", subject, err)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "document is empty, exceeds 512 KB, or could not be parsed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success":  true,
		"imported": len(added),
		"skipped":  skipped,
		"items":    added,
	})
}

func (h *AIExtraHandler) KnowledgeDelete(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	if h.Knowledge == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "knowledge base unavailable"})
		return
	}
	err := h.Knowledge.Delete(c.Param("knowledgeId"))
	h.record(c, principal, "ai.knowledge.delete", c.Param("knowledgeId"), err)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIExtraHandler) Tokens(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	items, err := h.Core.MCPTokens(c.Request.Context())
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tokens": items, "endpoint": mcpserver.ServerPath})
}

func (h *AIExtraHandler) CreateToken(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input generated.V8MCPTokenInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "令牌参数无效"})
		return
	}
	ttl := time.Duration(0)
	if input.Days > 0 {
		ttl = time.Duration(input.Days) * 24 * time.Hour
	}
	policy := core.MCPTokenPolicy{Hosts: input.Hosts, Clusters: input.Clusters, Projects: input.Projects, Tools: input.Tools, AllowedIPs: input.AllowedIps, RatePerMinute: input.RatePerMinute, Approval: input.Approval}
	token, secret, err := h.Core.CreateMCPToken(c.Request.Context(), principal.ID, principal.Username, input.Name, input.Scope, ttl, policy)
	h.record(c, principal, "mcp.token.create", token.Name+" ("+token.Scope+")", err)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "token": token, "secret": secret})
}

func (h *AIExtraHandler) DeleteToken(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	err := h.Core.DeleteMCPToken(c.Request.Context(), c.Param("tokenId"))
	h.record(c, principal, "mcp.token.delete", c.Param("tokenId"), err)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// UpdateToken replaces a token's restrictions (hosts, tools, addresses,
// rate, approval); its secret and scope stay as they are.
func (h *AIExtraHandler) UpdateToken(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input generated.V8MCPTokenPolicy
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "令牌限制无效"})
		return
	}
	token, err := h.Core.UpdateMCPTokenPolicy(c.Request.Context(), c.Param("tokenId"), core.MCPTokenPolicy{Hosts: input.Hosts, Clusters: input.Clusters, Projects: input.Projects, Tools: input.Tools, AllowedIPs: input.AllowedIps, RatePerMinute: input.RatePerMinute, Approval: input.Approval})
	h.record(c, principal, "mcp.token.update", c.Param("tokenId"), err)
	if errors.Is(err, core.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "地址格式不对（填 IP 或 CIDR，如 10.0.0.0/8），或频率超出 1～1000"})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "token": token, "secret": ""})
}

// Calls lists recent MCP tool calls, optionally of one token.
func (h *AIExtraHandler) Calls(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	if h.Audit == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "calls": []any{}})
		return
	}
	events, err := h.Audit.List(c.Request.Context(), audit.Filter{Action: "mcp.server.call", Limit: 500})
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	denied, _ := h.Audit.List(c.Request.Context(), audit.Filter{Action: "mcp.server.denied", Limit: 100})
	limited, _ := h.Audit.List(c.Request.Context(), audit.Filter{Action: "mcp.server.limited", Limit: 100})
	events = append(append(events, denied...), limited...)
	// Newest first across the three kinds, so the list reads as one timeline.
	sort.SliceStable(events, func(i, j int) bool { return events[i].CreatedAt.After(events[j].CreatedAt) })
	tokenID := strings.TrimSpace(c.Query("tokenId"))
	if tokenID != "" {
		mine := events[:0:0]
		for _, event := range events {
			if strings.Contains(event.Message, "["+tokenID+"]") {
				mine = append(mine, event)
			}
		}
		events = mine
	}
	calls := make([]gin.H, 0, len(events))
	for _, event := range events {
		var elapsed int64
		if event.StartedAt != nil && event.CompletedAt != nil {
			elapsed = event.CompletedAt.Sub(*event.StartedAt).Milliseconds()
		}
		calls = append(calls, gin.H{"id": event.ID, "action": event.Action, "tool": event.Target, "hostId": event.HostID, "outcome": event.Outcome, "message": event.Message, "elapsedMs": elapsed, "createdAt": event.CreatedAt})
		if len(calls) >= 200 {
			break
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "calls": calls, "stats": mcpCallStats(events)})
}

func (h *AIExtraHandler) Approvals(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	approvals, err := h.Core.MCPApprovals(c.Request.Context())
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "approvals": approvals})
}

// DecideApproval approves (and runs) or rejects a change an MCP client
// asked for under a token that holds changes for approval.
func (h *AIExtraHandler) DecideApproval(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input generated.V8MCPApprovalDecision
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid decision"})
		return
	}
	_, err := h.Core.DecideMCPApproval(c.Request.Context(), c.Param("approvalId"), input.Approve, principal.Username)
	action := map[bool]string{true: "mcp.approval.approve", false: "mcp.approval.reject"}[input.Approve]
	h.record(c, principal, action, c.Param("approvalId"), err)
	if errors.Is(err, core.ErrApprovalClosed) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	h.Approvals(c)
}

func (h *AIExtraHandler) mcpClient(c *gin.Context) (server.Principal, bool) {
	principal, ok := h.admin(c)
	if ok && h.MCPClient == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "MCP client unavailable"})
		return principal, false
	}
	return principal, ok
}

func (h *AIExtraHandler) Servers(c *gin.Context) {
	if _, ok := h.mcpClient(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "servers": h.MCPClient.Servers(c.Request.Context())})
}

func (h *AIExtraHandler) SaveServer(c *gin.Context) {
	principal, ok := h.mcpClient(c)
	if !ok {
		return
	}
	var input struct {
		Name         string            `json:"name"`
		URL          string            `json:"url"`
		Enabled      *bool             `json:"enabled"`
		AllowChanges bool              `json:"allowChanges"`
		Headers      map[string]string `json:"headers"`
		KeepHeaders  []string          `json:"keepHeaders"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "MCP 服务器参数无效"})
		return
	}
	enabled := input.Enabled == nil || *input.Enabled
	view, err := h.MCPClient.Save(c.Request.Context(), mcpserver.External{ID: c.Param("serverId"), Name: input.Name, URL: input.URL, Enabled: enabled, AllowChanges: input.AllowChanges, Headers: input.Headers}, input.KeepHeaders)
	h.record(c, principal, "mcp.server.save", input.Name, err)
	if errors.Is(err, mcpserver.ErrExternalInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if errors.Is(err, mcpserver.ErrExternalNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "MCP server not found"})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "server": view})
}

func (h *AIExtraHandler) DeleteServer(c *gin.Context) {
	principal, ok := h.mcpClient(c)
	if !ok {
		return
	}
	err := h.MCPClient.Delete(c.Request.Context(), c.Param("serverId"))
	h.record(c, principal, "mcp.server.delete", c.Param("serverId"), err)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "MCP server not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIExtraHandler) TestServer(c *gin.Context) {
	if _, ok := h.mcpClient(c); !ok {
		return
	}
	view, err := h.MCPClient.Test(c.Request.Context(), c.Param("serverId"))
	if errors.Is(err, mcpserver.ErrExternalNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "MCP server not found"})
		return
	}
	message := ""
	if err != nil {
		message = err.Error()
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "server": view, "error": message})
}

func (h *AIExtraHandler) Fallback(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "fallback": h.Core.Fallback(c.Request.Context())})
}

func (h *AIExtraHandler) SaveFallback(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input core.Fallback
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid backup model"})
		return
	}
	saved, err := h.Core.SetFallback(c.Request.Context(), input)
	h.record(c, principal, "ai.fallback.update", "fallback", err)
	if errors.Is(err, core.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid backup model"})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "could not save the backup model"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "fallback": saved})
}

// Privacy is what the panel masks before anything goes to the model.
func (h *AIExtraHandler) Privacy(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "privacy": h.Core.Privacy(c.Request.Context()).View()})
}

func (h *AIExtraHandler) SavePrivacy(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		Redact        *bool `json:"redact"`
		MaskAddresses bool  `json:"maskAddresses"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Redact == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "redact must be true or false"})
		return
	}
	saved, err := h.Core.SetPrivacy(c.Request.Context(), core.PrivacyView{Redact: *input.Redact, MaskAddresses: input.MaskAddresses})
	h.record(c, principal, "ai.privacy.update", fmt.Sprintf("redact=%t maskAddresses=%t", *input.Redact, input.MaskAddresses), err)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "could not save the privacy setting"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "privacy": saved})
}

func (h *AIExtraHandler) ScheduledTasks(c *gin.Context) {
	if _, ok := h.automation(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tasks": h.Automation.Tasks(c.Request.Context())})
}

func (h *AIExtraHandler) SaveScheduledTasks(c *gin.Context) {
	principal, ok := h.automation(c)
	if !ok {
		return
	}
	var input struct {
		Tasks []aiauto.Task `json:"tasks"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid tasks"})
		return
	}
	tasks, err := h.Automation.SaveTasks(c.Request.Context(), input.Tasks, principal.ID)
	h.record(c, principal, "ai.tasks.update", "tasks", err)
	if errors.Is(err, aiauto.ErrTaskInvalid) || errors.Is(err, aiauto.ErrTaskLimit) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tasks": tasks})
}

func (h *AIExtraHandler) RunScheduledTask(c *gin.Context) {
	principal, ok := h.automation(c)
	if !ok {
		return
	}
	report, err := h.Automation.RunTask(c.Request.Context(), c.Param("taskId"))
	h.record(c, principal, "ai.task.run", c.Param("taskId"), err)
	switch {
	case errors.Is(err, aiauto.ErrTaskNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, aiauto.ErrNoRunAs):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case err != nil && report.ID == "":
		writeAIServiceError(c, err)
	default:
		c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
	}
}

// RotateTaskWebhook issues a new webhook secret for a task (plan A7); it is
// shown once and the old one stops working.
func (h *AIExtraHandler) RotateTaskWebhook(c *gin.Context) {
	principal, ok := h.automation(c)
	if !ok {
		return
	}
	secret, err := h.Automation.RotateWebhook(c.Request.Context(), c.Param("taskId"))
	h.record(c, principal, "ai.task.webhook", c.Param("taskId"), err)
	switch {
	case errors.Is(err, aiauto.ErrTaskNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, aiauto.ErrNotWebhook):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这个任务不是由 Webhook 触发的"})
	case err != nil:
		writeAIServiceError(c, err)
	default:
		c.JSON(http.StatusOK, gin.H{"success": true, "secret": secret, "path": "/hooks/ai/" + c.Param("taskId")})
	}
}

func (h *AIExtraHandler) Runbooks(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "runbooks": h.Core.Runbooks(c.Request.Context())})
}

// RunRunbook executes a runbook's steps on one host as a task. The request
// carries the approval: confirm must be true and the step count must match
// what the administrator reviewed.
func (h *AIExtraHandler) RunRunbook(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		HostID  string `json:"hostId"`
		Steps   int    `json:"steps"`
		Confirm bool   `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirm || strings.TrimSpace(input.HostID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "pick a host and confirm the steps"})
		return
	}
	var book core.Runbook
	for _, item := range h.Core.Runbooks(c.Request.Context()) {
		if item.ID == c.Param("runbookId") {
			book = item
		}
	}
	if book.ID == "" {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "runbook not found"})
		return
	}
	if len(book.Actions) == 0 || len(book.Actions) != input.Steps {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "the runbook's steps changed; review them again"})
		return
	}
	task, err := h.RunbookRunner.Start(c.Request.Context(), hosts.User{ID: principal.ID, Role: principal.Role}, book.Name, input.HostID, book.Actions)
	h.record(c, principal, "ai.runbook.run", book.Name+" @ "+input.HostID, err)
	switch {
	case errors.Is(err, runbook.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
	default:
		c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task})
	}
}

func (h *AIExtraHandler) SaveRunbooks(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		Runbooks []core.Runbook `json:"runbooks"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid runbooks"})
		return
	}
	runbooks, err := h.Core.SetRunbooks(c.Request.Context(), input.Runbooks)
	h.record(c, principal, "ai.runbooks.update", "runbooks", err)
	if errors.Is(err, core.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "at most 50 runbooks, 30 steps each, commands up to 4000 characters"})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "could not save the runbooks"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "runbooks": runbooks})
}

// HostPolicy lists hosts whose AI access is read-only or off; every other
// host has full access.
func (h *AIExtraHandler) HostPolicy(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "policies": h.Core.HostPolicies(c.Request.Context())})
}

func (h *AIExtraHandler) SaveHostPolicy(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		Policies map[string]string `json:"policies"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || len(input.Policies) > 1000 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host policy"})
		return
	}
	policies, err := h.Core.SetHostPolicies(c.Request.Context(), input.Policies)
	h.record(c, principal, "ai.host_policy.update", "host-policy", err)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "could not save the host policy"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "policies": policies})
}

// Traces lists recent AI requests (or those whose ID starts with q).
func (h *AIExtraHandler) Traces(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "traces": h.Core.Traces(c.Request.Context(), c.Query("q"), queryIntValue(c.Query("limit"), 50))})
}

// TraceDetail is one request's stages and timings.
func (h *AIExtraHandler) TraceDetail(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	trace, err := h.Core.Trace(c.Request.Context(), c.Param("requestId"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "没有找到这个请求（只保留最近 300 个）"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "trace": trace})
}

// KnowledgeConfirm marks an AI-written entry as checked by a person (or
// takes the mark back); confirmed entries rank first in searches.
func (h *AIExtraHandler) KnowledgeConfirm(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	if h.Knowledge == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "knowledge base unavailable"})
		return
	}
	var input generated.V8AIKnowledgeConfirmInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "参数无效"})
		return
	}
	err := h.Knowledge.SetConfirmed(c.Param("knowledgeId"), input.Confirmed)
	h.record(c, principal, "ai.knowledge.confirm", c.Param("knowledgeId"), err)
	if errors.Is(err, aiops.ErrKnowledgeNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "知识条目不存在"})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func reportJudge(username, id string) string {
	if username != "" {
		return username
	}
	return id
}
