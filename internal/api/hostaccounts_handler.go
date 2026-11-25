package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostaccounts"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// HostAccountsHandler manages a Linux host's system users, groups, sudo
// rules and FTP accounts. Admins only; every change is audited.
type HostAccountsHandler struct {
	// For returns the service acting as user; nil when host execution is
	// unavailable.
	For   func(user hosts.User) *hostaccounts.Service
	Audit *audit.Service
}

func RegisterHostAccountRoutes(group *gin.RouterGroup, handler *HostAccountsHandler) {
	group.GET(generated.GinPath("hostaccounts.list"), handler.List)
	group.POST(generated.GinPath("hostaccounts.userCreate"), handler.CreateUser)
	group.PUT(generated.GinPath("hostaccounts.userUpdate"), handler.UpdateUser)
	group.POST(generated.GinPath("hostaccounts.userPassword"), handler.Password)
	group.POST(generated.GinPath("hostaccounts.userDelete"), handler.DeleteUser)
	group.POST(generated.GinPath("hostaccounts.groupCreate"), handler.CreateGroup)
	group.POST(generated.GinPath("hostaccounts.groupDelete"), handler.DeleteGroup)
	group.GET(generated.GinPath("hostaccounts.ftp"), handler.FTP)
	group.POST(generated.GinPath("hostaccounts.ftpSetup"), handler.SetupFTP)
	group.POST(generated.GinPath("hostaccounts.ftpCreate"), handler.CreateFTP)
	group.PUT(generated.GinPath("hostaccounts.ftpUpdate"), handler.UpdateFTP)
	group.POST(generated.GinPath("hostaccounts.ftpDelete"), handler.DeleteFTP)
}

func (h *HostAccountsHandler) ready(c *gin.Context) (server.Principal, *hostaccounts.Service, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, nil, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, nil, false
	}
	var service *hostaccounts.Service
	if h != nil && h.For != nil {
		service = h.For(hosts.User{ID: principal.ID, Role: principal.Role})
	}
	if service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host account management is unavailable"})
		return server.Principal{}, nil, false
	}
	return principal, service, true
}

// bind reads the JSON body; an empty body is allowed for routes whose
// fields are all optional.
func bindHostAccount(c *gin.Context, target any, optional bool) bool {
	if optional && c.Request.ContentLength == 0 {
		return true
	}
	if c.ShouldBindJSON(target) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return false
	}
	return true
}

func (h *HostAccountsHandler) record(c *gin.Context, principal server.Principal, action, target string, err error) {
	outcome, message := "success", ""
	if err != nil {
		outcome, message = "failure", err.Error()
		if len(message) > 300 {
			message = message[:300]
		}
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "hostaccounts." + action, HostID: c.Param("hostId"), Target: target, Outcome: outcome, Message: message})
}

func writeHostAccountError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, hostaccounts.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, hosts.ErrHostNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
	case errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
	case errors.Is(err, hostaccounts.ErrUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "这台主机暂时无法管理账号（Agent 离线或不支持）"})
	case errors.Is(err, context.DeadlineExceeded):
		c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "主机执行超时"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	}
}

// done answers a change and records it in the audit log.
func (h *HostAccountsHandler) done(c *gin.Context, principal server.Principal, action, target string, err error, extra gin.H) {
	h.record(c, principal, action, target, err)
	if err != nil {
		writeHostAccountError(c, err)
		return
	}
	body := gin.H{"success": true}
	for key, value := range extra {
		body[key] = value
	}
	c.JSON(http.StatusOK, body)
}

func (h *HostAccountsHandler) List(c *gin.Context) {
	_, service, ok := h.ready(c)
	if !ok {
		return
	}
	accounts, err := service.List(c.Request.Context(), c.Param("hostId"))
	if err != nil {
		writeHostAccountError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "accounts": accounts})
}

func (h *HostAccountsHandler) CreateUser(c *gin.Context) {
	principal, service, ok := h.ready(c)
	if !ok {
		return
	}
	var input hostaccounts.UserInput
	if !bindHostAccount(c, &input, false) {
		return
	}
	h.done(c, principal, "user.create", input.Name, service.CreateUser(c.Request.Context(), c.Param("hostId"), input), nil)
}

func (h *HostAccountsHandler) UpdateUser(c *gin.Context) {
	principal, service, ok := h.ready(c)
	if !ok {
		return
	}
	var input hostaccounts.UserInput
	if !bindHostAccount(c, &input, false) {
		return
	}
	input.Name, input.Password = c.Param("name"), ""
	h.done(c, principal, "user.update", input.Name, service.UpdateUser(c.Request.Context(), c.Param("hostId"), input), nil)
}

func (h *HostAccountsHandler) Password(c *gin.Context) {
	principal, service, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8SystemUserPassword
	if !bindHostAccount(c, &input, false) {
		return
	}
	h.done(c, principal, "user.password", c.Param("name"), service.SetPassword(c.Request.Context(), c.Param("hostId"), c.Param("name"), input.Password), nil)
}

func (h *HostAccountsHandler) DeleteUser(c *gin.Context) {
	principal, service, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8SystemUserDelete
	if !bindHostAccount(c, &input, true) {
		return
	}
	h.done(c, principal, "user.delete", c.Param("name"), service.DeleteUser(c.Request.Context(), c.Param("hostId"), c.Param("name"), input.RemoveHome), nil)
}

func (h *HostAccountsHandler) CreateGroup(c *gin.Context) {
	principal, service, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8SystemGroupInput
	if !bindHostAccount(c, &input, false) {
		return
	}
	h.done(c, principal, "group.create", input.Name, service.CreateGroup(c.Request.Context(), c.Param("hostId"), input.Name), nil)
}

func (h *HostAccountsHandler) DeleteGroup(c *gin.Context) {
	principal, service, ok := h.ready(c)
	if !ok {
		return
	}
	h.done(c, principal, "group.delete", c.Param("name"), service.DeleteGroup(c.Request.Context(), c.Param("hostId"), c.Param("name")), nil)
}

func (h *HostAccountsHandler) FTP(c *gin.Context) {
	_, service, ok := h.ready(c)
	if !ok {
		return
	}
	status, err := service.FTP(c.Request.Context(), c.Param("hostId"))
	if err != nil {
		writeHostAccountError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "ftp": status})
}

func (h *HostAccountsHandler) SetupFTP(c *gin.Context) {
	principal, service, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8FTPSetup
	if !bindHostAccount(c, &input, true) {
		return
	}
	h.done(c, principal, "ftp.setup", "vsftpd", service.SetupFTP(c.Request.Context(), c.Param("hostId"), input.ForceTls), nil)
}

const ftpACLWarning = "这台主机不支持 ACL，文件夹已改为归该 FTP 账号所有；同一文件夹里其他程序写入的文件可能需要手动调整权限"

func (h *HostAccountsHandler) CreateFTP(c *gin.Context) {
	principal, service, ok := h.ready(c)
	if !ok {
		return
	}
	var input hostaccounts.FTPInput
	if !bindHostAccount(c, &input, false) {
		return
	}
	warn, err := service.CreateFTPAccount(c.Request.Context(), c.Param("hostId"), input)
	h.done(c, principal, "ftp.create", input.Name, err, ftpWarning(warn))
}

func (h *HostAccountsHandler) UpdateFTP(c *gin.Context) {
	principal, service, ok := h.ready(c)
	if !ok {
		return
	}
	var input hostaccounts.FTPInput
	if !bindHostAccount(c, &input, false) {
		return
	}
	input.Name = c.Param("name")
	warn, err := service.UpdateFTPAccount(c.Request.Context(), c.Param("hostId"), input)
	h.done(c, principal, "ftp.update", input.Name, err, ftpWarning(warn))
}

func ftpWarning(warn bool) gin.H {
	if !warn {
		return nil
	}
	return gin.H{"warning": ftpACLWarning}
}

func (h *HostAccountsHandler) DeleteFTP(c *gin.Context) {
	principal, service, ok := h.ready(c)
	if !ok {
		return
	}
	h.done(c, principal, "ftp.delete", c.Param("name"), service.DeleteFTPAccount(c.Request.Context(), c.Param("hostId"), c.Param("name")), nil)
}
