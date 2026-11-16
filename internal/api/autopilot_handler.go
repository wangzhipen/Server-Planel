package api

import (
	"errors"
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/autopilot"
	"github.com/dapenginfo/server-panel-v4/internal/remedy"
	"github.com/gin-gonic/gin"
)

// AutopilotHandler serves the daily brief and the settings that let the
// panel look after the hosts by itself (administrators).
type AutopilotHandler struct {
	Autopilot *autopilot.Service
	Audit     *audit.Service
	// Remedies keeps the fix track record (trust ladder).
	Remedies *remedy.Service
}

func RegisterAutopilotRoutes(group *gin.RouterGroup, handler *AutopilotHandler) {
	group.GET(generated.GinPath("aiops.brief"), handler.Brief)
	group.POST(generated.GinPath("aiops.brief.send"), handler.SendBrief)
	group.GET(generated.GinPath("aiops.weekly"), handler.Weekly)
	group.GET(generated.GinPath("aiops.metrics"), handler.Metrics)
	group.POST(generated.GinPath("aiops.weekly.send"), handler.SendWeekly)
	group.GET(generated.GinPath("aiops.settings"), handler.Settings)
	group.PUT(generated.GinPath("aiops.settings.save"), handler.SaveSettings)
}

func (h *AutopilotHandler) admin(c *gin.Context) bool {
	actor, ok := actorFromContext(c)
	if !ok {
		return false
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return false
	}
	if h == nil || h.Autopilot == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "autopilot is unavailable"})
		return false
	}
	return true
}

func (h *AutopilotHandler) Brief(c *gin.Context) {
	if !h.admin(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "brief": h.Autopilot.Brief(c.Request.Context())})
}

// SendBrief pushes the brief now (to try the channels).
func (h *AutopilotHandler) SendBrief(c *gin.Context) {
	if !h.admin(c) {
		return
	}
	brief, sent := h.Autopilot.SendBrief(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{"success": true, "brief": brief, "sent": sent})
}

// Weekly is the weekly report as it would be sent now, with its text.
func (h *AutopilotHandler) Weekly(c *gin.Context) {
	if !h.admin(c) {
		return
	}
	report := h.Autopilot.Weekly(c.Request.Context())
	title, text := report.Text(h.Autopilot.Location)
	c.JSON(http.StatusOK, gin.H{"success": true, "weekly": report, "title": title, "text": text})
}

// Metrics are the overview's key numbers and the health score trend.
func (h *AutopilotHandler) Metrics(c *gin.Context) {
	if !h.admin(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "metrics": h.Autopilot.Metrics(c.Request.Context())})
}

// SendWeekly pushes the weekly report now (to try the channels).
func (h *AutopilotHandler) SendWeekly(c *gin.Context) {
	if !h.admin(c) {
		return
	}
	report, sent := h.Autopilot.SendWeekly(c.Request.Context())
	title, text := report.Text(h.Autopilot.Location)
	c.JSON(http.StatusOK, gin.H{"success": true, "weekly": report, "title": title, "text": text, "sent": sent})
}

type runbookTemplateView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Steps       int    `json:"steps"`
}

func (h *AutopilotHandler) Settings(c *gin.Context) {
	if !h.admin(c) {
		return
	}
	templates := []runbookTemplateView{}
	for _, item := range remedy.Templates() {
		templates = append(templates, runbookTemplateView{ID: item.ID, Name: item.Name, Description: item.Description, Category: item.Category, Steps: len(item.Actions)})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": h.Autopilot.Settings(c.Request.Context()), "templates": templates, "suggestedPanelUrl": requestBaseURL(c)})
}

// requestBaseURL is the address the browser opened the panel at.
func requestBaseURL(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := c.Request.Host
	if forwarded := strings.TrimSpace(strings.Split(c.GetHeader("X-Forwarded-Host"), ",")[0]); forwarded != "" {
		host = forwarded
	}
	return scheme + "://" + host
}

func (h *AutopilotHandler) SaveSettings(c *gin.Context) {
	if !h.admin(c) {
		return
	}
	actor, _ := actorFromContext(c)
	var input autopilot.Settings
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid settings"})
		return
	}
	before := h.Autopilot.Settings(c.Request.Context()).Autonomy
	saved, err := h.Autopilot.Save(c.Request.Context(), input)
	if err == nil && h.Remedies != nil {
		h.Remedies.LogSettingsChange(c.Request.Context(), actor.ID, before, saved.Autonomy)
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "aiops.settings.save", Outcome: outcomeOf(err)})
	switch {
	case errors.Is(err, autopilot.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true, "settings": saved})
	}
}

// RegisterRemedyTrackRoutes serves the fix track record and the trust
// ladder (design T).
func RegisterRemedyTrackRoutes(group *gin.RouterGroup, handler *AutopilotHandler) {
	group.GET(generated.GinPath("aiops.remedy.track"), handler.RemedyTrack)
	group.POST(generated.GinPath("aiops.remedy.ladder"), handler.RemedyLadder)
}

// RemedyTrack is each category's record over 90 days and the step up it
// supports; with ?category= also its runs and ladder changes.
func (h *AutopilotHandler) RemedyTrack(c *gin.Context) {
	if !h.admin(c) {
		return
	}
	if h.Remedies == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": remedy.ErrNoTrack.Error()})
		return
	}
	category := strings.TrimSpace(c.Query("category"))
	view, err := h.Remedies.Track(c.Request.Context(), category, true)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "categories": view.Categories, "runs": view.Runs, "ladder": view.Ladder})
}

// RemedyLadder steps a category up (a suggestion the administrator took)
// or down. It needs a recent identity check (internal/web/reauth.go).
func (h *AutopilotHandler) RemedyLadder(c *gin.Context) {
	if !h.admin(c) {
		return
	}
	actor, _ := actorFromContext(c)
	var input generated.V8RemedyLadderInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid ladder change"})
		return
	}
	if h.Remedies == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": remedy.ErrNoTrack.Error()})
		return
	}
	before := h.Autopilot.Settings(c.Request.Context()).Autonomy.Actions[input.Category]
	entry, err := h.Remedies.Step(c.Request.Context(), actor.ID, strings.TrimSpace(input.Category), strings.TrimSpace(input.To), input.Hosts, "")
	action := "remedy.promote"
	if err == nil && entry.Reason == remedy.ReasonManual {
		action = "remedy.demote"
	} else if err != nil && input.To == remedy.ModeSuggest {
		action = "remedy.demote"
	}
	message := before + " -> " + input.To
	if err != nil {
		message = err.Error()
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: action, Target: input.Category, Outcome: outcomeOf(err), Message: message})
	switch {
	case errors.Is(err, remedy.ErrLadder):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true, "entry": entry, "settings": h.Autopilot.Settings(c.Request.Context())})
	}
}
