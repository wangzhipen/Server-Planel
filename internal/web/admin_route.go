package web

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// userProblem is an input the operator can correct (HTTP 400).
type userProblem string

func (p userProblem) Error() string { return string(p) }

// adminInput lets an admin's request through and reads its body.
func adminInput(c *gin.Context, available bool, input any) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return principal, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return principal, false
	}
	if !available {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "this function is unavailable"})
		return principal, false
	}
	// A read or a delete has no body.
	if input != nil && c.ShouldBindJSON(input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return principal, false
	}
	return principal, true
}

// answer sends what a handler found, or why it failed.
func answer(c *gin.Context, out gin.H, err error) {
	var problem userProblem
	switch {
	case errors.As(err, &problem):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": string(problem)})
	case err != nil:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	default:
		if out == nil {
			out = gin.H{}
		}
		out["success"] = true
		c.JSON(http.StatusOK, out)
	}
}

// recordAdmin writes a change to the audit log; a refused input changed
// nothing and is left out.
func recordAdmin(c *gin.Context, service *audit.Service, principal server.Principal, action, hostID, target string, err error) {
	var problem userProblem
	if errors.As(err, &problem) {
		return
	}
	event := audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, HostID: hostID, Target: target, Outcome: "success"}
	if err != nil {
		event.Outcome, event.Message = "failure", err.Error()
	}
	audit.RecordBestEffort(c.Request.Context(), service, event)
}
