package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/gitdeploy"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// GitDeployHandler serves applications deployed from Git (admin).
type GitDeployHandler struct {
	service *gitdeploy.Service
	audit   *audit.Service
	// checkHost confirms the user may run commands on the host.
	checkHost func(hosts.User, string) error
}

func NewGitDeployHandler(service *gitdeploy.Service, auditService *audit.Service, checkHost func(hosts.User, string) error) *GitDeployHandler {
	return &GitDeployHandler{service: service, audit: auditService, checkHost: checkHost}
}

func RegisterGitDeployRoutes(group *gin.RouterGroup, handler *GitDeployHandler) {
	group.GET(generated.GinPath("gitdeploy.apps"), handler.Apps)
	group.POST(generated.GinPath("gitdeploy.create"), handler.Create)
	group.PUT(generated.GinPath("gitdeploy.update"), handler.Update)
	group.DELETE(generated.GinPath("gitdeploy.delete"), handler.Delete)
	group.POST(generated.GinPath("gitdeploy.secret"), handler.Secret)
	group.GET(generated.GinPath("gitdeploy.runs"), handler.Runs)
	group.POST(generated.GinPath("gitdeploy.deploy"), handler.Deploy)
	group.GET(generated.GinPath("gitdeploy.releases"), handler.Releases)
	group.GET(generated.GinPath("gitdeploy.env"), handler.Env)
	group.PUT(generated.GinPath("gitdeploy.envSave"), handler.SaveEnv)
	group.POST(generated.GinPath("gitdeploy.envRestore"), handler.RestoreEnv)
	group.GET(generated.GinPath("gitdeploy.recent"), handler.Recent)
	group.GET(generated.GinPath("gitdeploy.previews"), handler.Previews)
	group.POST(generated.GinPath("gitdeploy.previewStart"), handler.StartPreview)
	group.DELETE(generated.GinPath("gitdeploy.previewRemove"), handler.RemovePreview)
}

func (h *GitDeployHandler) ready(c *gin.Context) (server.Principal, hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, hosts.User{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, hosts.User{}, false
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "git deploy is unavailable"})
		return server.Principal{}, hosts.User{}, false
	}
	return principal, hosts.User{ID: principal.ID, Role: principal.Role}, true
}

func (h *GitDeployHandler) record(c *gin.Context, principal server.Principal, action, hostID, target string, err error) {
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, HostID: hostID, Target: target, Outcome: outcome})
}

func writeGitDeployError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gitdeploy.ErrInvalid):
		message := err.Error()
		if _, reason, ok := strings.Cut(message, ": "); ok {
			message = reason
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": message})
	case errors.Is(err, gitdeploy.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "应用不存在"})
	case errors.Is(err, gitdeploy.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这个应用正在部署，请等它结束"})
	case errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	}
}

// appView is an app as the browser sees it: no sealed fields.
func appView(app gitdeploy.App) gin.H {
	version := 0
	if count := len(app.EnvVersions); count > 0 {
		version = app.EnvVersions[count-1].Version
	}
	return gin.H{"id": app.ID, "name": app.Name, "hostId": app.HostID, "repo": app.Repo, "branch": app.Branch, "dir": app.Dir, "build": app.Build, "preDeploy": app.PreDeploy, "deploy": app.Deploy, "mode": app.Mode, "composeFile": app.ComposeFile, "healthUrl": app.HealthURL, "healthSeconds": app.HealthSeconds, "keep": app.Keep, "previews": app.Previews, "previewDeploy": app.PreviewDeploy, "previewStop": app.PreviewStop, "previewPort": app.PreviewPort, "previewUrl": app.PreviewURL, "owner": app.Owner, "createdAt": app.CreatedAt, "updatedAt": app.UpdatedAt, "envVersion": version, "webhookPath": "/hooks/deploy/" + app.ID}
}

func (h *GitDeployHandler) Apps(c *gin.Context) {
	if _, _, ok := h.ready(c); !ok {
		return
	}
	apps, err := h.service.Apps(c.Request.Context())
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	views := []gin.H{}
	for _, app := range apps {
		view := appView(app)
		if runs, err := h.service.Runs(c.Request.Context(), app.ID); err == nil && len(runs) > 0 {
			last := runs[0]
			last.Log = ""
			view["lastRun"] = last
		}
		views = append(views, view)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "apps": views})
}

func (h *GitDeployHandler) bindApp(c *gin.Context, user hosts.User) (gitdeploy.App, bool) {
	var input gitdeploy.App
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return input, false
	}
	if h.checkHost != nil {
		if err := h.checkHost(user, strings.TrimSpace(input.HostID)); err != nil {
			writeGitDeployError(c, err)
			return input, false
		}
	}
	return input, true
}

func (h *GitDeployHandler) Create(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	input, ok := h.bindApp(c, user)
	if !ok {
		return
	}
	app, secret, err := h.service.Create(c.Request.Context(), principal.ID, input)
	h.record(c, principal, "gitdeploy.create", input.HostID, input.Name, err)
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "app": appView(app), "secret": secret})
}

func (h *GitDeployHandler) Update(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	input, ok := h.bindApp(c, user)
	if !ok {
		return
	}
	app, err := h.service.Update(c.Request.Context(), c.Param("appId"), input)
	h.record(c, principal, "gitdeploy.update", input.HostID, app.Name, err)
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "app": appView(app)})
}

func (h *GitDeployHandler) Delete(c *gin.Context) {
	principal, _, ok := h.ready(c)
	if !ok {
		return
	}
	app, _ := h.service.Get(c.Request.Context(), c.Param("appId"))
	err := h.service.Delete(c.Request.Context(), c.Param("appId"))
	h.record(c, principal, "gitdeploy.delete", app.HostID, app.Name, err)
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *GitDeployHandler) Secret(c *gin.Context) {
	principal, _, ok := h.ready(c)
	if !ok {
		return
	}
	app, _ := h.service.Get(c.Request.Context(), c.Param("appId"))
	secret, err := h.service.RotateSecret(c.Request.Context(), c.Param("appId"))
	h.record(c, principal, "gitdeploy.secret", app.HostID, app.Name, err)
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "secret": secret})
}

func (h *GitDeployHandler) Runs(c *gin.Context) {
	if _, _, ok := h.ready(c); !ok {
		return
	}
	if _, err := h.service.Get(c.Request.Context(), c.Param("appId")); err != nil {
		writeGitDeployError(c, err)
		return
	}
	runs, err := h.service.Runs(c.Request.Context(), c.Param("appId"))
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "runs": runs})
}

func (h *GitDeployHandler) Deploy(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Release string `json:"release"`
	}
	if c.Request.ContentLength != 0 && c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	app, err := h.service.Get(c.Request.Context(), c.Param("appId"))
	if err == nil && h.checkHost != nil {
		err = h.checkHost(user, app.HostID)
	}
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	trigger, action := "manual", "gitdeploy.deploy"
	if input.Release != "" {
		trigger, action = "rollback", "gitdeploy.rollback"
	}
	run, err := h.service.Start(c.Request.Context(), app.ID, trigger, user, principal.Username, input.Release)
	h.record(c, principal, action, app.HostID, app.Name, err)
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "run": run})
}

func (h *GitDeployHandler) Releases(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	releases, err := h.service.Releases(c.Request.Context(), user, c.Param("appId"))
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "releases": releases})
}

func (h *GitDeployHandler) Env(c *gin.Context) {
	if _, _, ok := h.ready(c); !ok {
		return
	}
	app, err := h.service.Get(c.Request.Context(), c.Param("appId"))
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	vars, version, err := h.service.CurrentEnv(app)
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	versions, err := h.service.Versions(app)
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "version": version, "vars": gitdeploy.Mask(vars), "versions": versions})
}

func (h *GitDeployHandler) SaveEnv(c *gin.Context) {
	principal, _, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Vars []gitdeploy.EnvInput `json:"vars"`
		Note string               `json:"note"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	app, _ := h.service.Get(c.Request.Context(), c.Param("appId"))
	version, err := h.service.SaveEnv(c.Request.Context(), c.Param("appId"), principal.Username, input.Note, input.Vars)
	h.record(c, principal, "gitdeploy.env", app.HostID, app.Name, err)
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "version": version})
}

func (h *GitDeployHandler) RestoreEnv(c *gin.Context) {
	principal, _, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Version int `json:"version"`
	}
	if c.ShouldBindJSON(&input) != nil || input.Version <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	app, _ := h.service.Get(c.Request.Context(), c.Param("appId"))
	version, err := h.service.RestoreEnv(c.Request.Context(), c.Param("appId"), principal.Username, input.Version)
	h.record(c, principal, "gitdeploy.envRestore", app.HostID, app.Name+" v"+strconv.Itoa(input.Version), err)
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "version": version})
}

// Recent lists runs that finished on a host recently (default: the last
// hour), so an alert can point at the release that may have caused it.
func (h *GitDeployHandler) Recent(c *gin.Context) {
	if _, _, ok := h.ready(c); !ok {
		return
	}
	since := time.Now().Add(-time.Hour).Unix()
	if value, err := strconv.ParseInt(c.Query("since"), 10, 64); err == nil && value > 0 {
		since = value
	}
	runs, err := h.service.Recent(c.Request.Context(), c.Query("hostId"), since)
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "runs": runs})
}

// writePreviewError is writeGitDeployError with the preview's own words for
// a busy or missing preview.
func writePreviewError(c *gin.Context, err error, appFound bool) {
	switch {
	case errors.Is(err, gitdeploy.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这个 PR 的预览正在部署或删除，请等它结束"})
	case errors.Is(err, gitdeploy.ErrNotFound) && appFound:
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "预览不存在"})
	default:
		writeGitDeployError(c, err)
	}
}

func (h *GitDeployHandler) Previews(c *gin.Context) {
	if _, _, ok := h.ready(c); !ok {
		return
	}
	previews, err := h.service.Previews(c.Request.Context(), c.Param("appId"))
	if err != nil {
		writeGitDeployError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "previews": previews})
}

// previewApp loads the app and checks the caller may work on its host.
func (h *GitDeployHandler) previewApp(c *gin.Context, user hosts.User) (gitdeploy.App, bool) {
	app, err := h.service.Get(c.Request.Context(), c.Param("appId"))
	if err == nil && h.checkHost != nil {
		err = h.checkHost(user, app.HostID)
	}
	if err != nil {
		writeGitDeployError(c, err)
		return app, false
	}
	return app, true
}

func (h *GitDeployHandler) StartPreview(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		PR     int    `json:"pr"`
		Branch string `json:"branch"`
		Title  string `json:"title"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	app, ok := h.previewApp(c, user)
	if !ok {
		return
	}
	preview, err := h.service.StartPreview(c.Request.Context(), app.ID, input.PR, input.Branch, input.Title, "manual", user, principal.Username)
	h.record(c, principal, "gitdeploy.preview", app.HostID, app.Name+" #"+strconv.Itoa(input.PR), err)
	if err != nil {
		writePreviewError(c, err, true)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "preview": preview})
}

func (h *GitDeployHandler) RemovePreview(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	pr, err := strconv.Atoi(c.Param("pr"))
	if err != nil || pr <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "PR 编号无效"})
		return
	}
	app, ok := h.previewApp(c, user)
	if !ok {
		return
	}
	preview, err := h.service.RemovePreview(c.Request.Context(), app.ID, pr, "manual", user, principal.Username)
	h.record(c, principal, "gitdeploy.previewRemove", app.HostID, app.Name+" #"+strconv.Itoa(pr), err)
	if err != nil {
		writePreviewError(c, err, true)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "preview": preview})
}
