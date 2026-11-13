package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/aieval"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// Model evaluation (plan A8): an administrator runs the operations task set
// against a provider's model and compares the scorecards.

func (h *AIExtraHandler) evals(c *gin.Context) (server.Principal, bool) {
	principal, ok := h.admin(c)
	if !ok {
		return principal, false
	}
	if h.Evals == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "model evaluation unavailable"})
		return principal, false
	}
	return principal, true
}

func writeEvalError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, aieval.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "已有一次评测在进行，请等它结束"})
	case errors.Is(err, aieval.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "evaluation not found"})
	case errors.Is(err, aieval.ErrUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "model evaluation unavailable"})
	default:
		writeAIServiceError(c, err)
	}
}

func (h *AIExtraHandler) ListEvals(c *gin.Context) {
	if _, ok := h.evals(c); !ok {
		return
	}
	runs, err := h.Evals.List(c.Request.Context(), 20)
	if err != nil {
		writeEvalError(c, err)
		return
	}
	scenarios, _ := aieval.Scenarios("ops")
	c.JSON(http.StatusOK, gin.H{"success": true, "runs": runs, "tasks": len(scenarios)})
}

func (h *AIExtraHandler) StartEval(c *gin.Context) {
	principal, ok := h.evals(c)
	if !ok {
		return
	}
	var input struct {
		ProviderID string `json:"providerId"`
		Model      string `json:"model"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "评测参数无效"})
		return
	}
	run, err := h.Evals.Start(c.Request.Context(), principal.ID, input.ProviderID, input.Model)
	h.record(c, principal, "ai.eval.start", input.ProviderID+" "+run.Model, err)
	if err != nil {
		writeEvalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "run": run})
}

func (h *AIExtraHandler) Eval(c *gin.Context) {
	if _, ok := h.evals(c); !ok {
		return
	}
	run, err := h.Evals.Get(c.Request.Context(), c.Param("evalId"))
	if err != nil {
		writeEvalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "run": run})
}
