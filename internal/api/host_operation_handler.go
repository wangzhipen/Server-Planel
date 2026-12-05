package api

import (
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"net/http"
	"regexp"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/htpasswd"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/gin-gonic/gin"
)

// HostOperationHandler exposes the closed host-operation vocabulary directly
// on the V8 gateway. It deliberately calls the Operations service rather than
// translating a request into a legacy HTTP handler.
type HostOperationHandler struct {
	service *hostoperations.Service
}

func NewHostOperationHandler(service *hostoperations.Service) *HostOperationHandler {
	return &HostOperationHandler{service: service}
}

func RegisterHostOperationRoutes(group *gin.RouterGroup, handler *HostOperationHandler) {
	group.POST(generated.GinPath("hosts.operations"), handler.Run)
}

func (h *HostOperationHandler) Run(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host operation service unavailable"})
		return
	}
	var input generated.V8HostOperationRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host operation request"})
		return
	}
	area := c.Param("area")
	if input.Area != area {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "operation area does not match request path"})
		return
	}
	request := protocol.OperationRequest{
		Area: input.Area, Action: input.Action, Name: input.Name, PID: input.Pid,
		Confirm: input.Confirm, Schedule: input.Schedule, Command: input.Command,
		Scope: input.Scope, User: input.User, Domain: input.Domain, Root: input.Root,
		Proxy: input.Proxy, Port: input.Port,
		Kind: input.Kind, Allow: input.Allow, AuthUser: input.AuthUser, RateLimit: input.RateLimit,
	}
	// A Basic Auth password is hashed here: the host only ever sees the hash.
	if input.AuthPassword != "" {
		if len(input.AuthPassword) < 6 || len(input.AuthPassword) > 128 {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "the password needs 6 to 128 characters"})
			return
		}
		hash, err := htpasswd.APR1(input.AuthPassword)
		if err != nil {
			attachCause(c, err)
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": hostOperationFailure(err)})
			return
		}
		request.AuthHash = hash
	}
	result, err := h.service.Run(c.Request.Context(), actor, c.Param("hostId"), request)
	if err != nil {
		writeHostOperationError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"hostId":  c.Param("hostId"),
		"area":    result.Area,
		"action":  result.Action,
		"result": gin.H{
			// The executor finished without error. Callers such as process
			// termination require an explicit terminal state, not just HTTP 200.
			"status":    "completed",
			"output":    result.Output,
			"source":    result.Source,
			"processes": result.Processes,
			"ports":     result.Ports,
		},
	})
}

func writeHostOperationError(c *gin.Context, err error) {
	attachCause(c, err)
	switch {
	case errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host operation denied"})
	case errors.Is(err, hostoperations.ErrCronSchedule):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "CRON_SCHEDULE", "message": "时间表达式无效：分 0-59、时 0-23、日 1-31、月 1-12、周 0-7 / Invalid schedule: minute 0-59, hour 0-23, day 1-31, month 1-12, weekday 0-7"})
	case errors.Is(err, hostoperations.ErrConfirmation), errors.Is(err, hostoperations.ErrInvalidRequest):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host operation request"})
	case errors.Is(err, hostoperations.ErrWebsiteACL):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "请先通过软件中心安装 POSIX ACL；网站只向 Nginx 工作进程授予 home 目录的遍历权限，不开放目录读取权限。"})
	case errors.Is(err, hostoperations.ErrWebsiteExists):
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "WEBSITE_EXISTS", "message": "网站已存在，请编辑它 / This website already exists; edit it instead."})
	case errors.Is(err, hostoperations.ErrUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host operation unavailable"})
	default:
		// Keep the browser message generic but record why, so a failing
		// Agent helper is diagnosable from the Panel log.
		logctx.Error(logctx.With(c.Request.Context(), logctx.Fields{Host: c.Param("hostId")}), "host operation failed", "area", c.Param("area"), "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": hostOperationFailure(err)})
	}
}

// hostOperationFailure carries the host's own reason to the browser, without
// anything that looks like a credential.
var (
	helperLogStamp = regexp.MustCompile(`\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2} `)
	helperExitTail = regexp.MustCompile(`\s*operation failed: exit status \d+$`)
)

func hostOperationFailure(err error) string {
	reason := strings.Join(strings.Fields(err.Error()), " ")
	lower := strings.ToLower(reason)
	for _, marker := range []string{"password", "passwd", "token", "secret", "api_key", "apikey", "authorization", "bearer ", "private key"} {
		if strings.Contains(lower, marker) {
			return "host operation failed"
		}
	}
	// The Agent's privileged helper ends its output with its own log line
	// ("2026/12/05 16:35:04 operation failed: exit status 1"): the timestamp
	// means nothing to the reader, and the exit status only repeats that the
	// command failed when the command already said why.
	reason = helperLogStamp.ReplaceAllString(reason, "")
	if trimmed := strings.TrimSpace(helperExitTail.ReplaceAllString(reason, "")); trimmed != "" {
		reason = trimmed
	}
	if runes := []rune(reason); len(runes) > 300 {
		reason = string(runes[len(runes)-300:])
	}
	return "host operation failed: " + reason
}
