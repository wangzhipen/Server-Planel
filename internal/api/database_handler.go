package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// DatabaseHandler is the V8 database transport. It invokes the database
// domain service directly and never forwards a request through the legacy
// HTTP mux.
type DatabaseHandler struct {
	service     *databaseservice.Service
	credentials *credentials.Resolver
	backups     databaseservice.BackupStore
	tasks       *taskcenter.Service
}

func NewDatabaseHandler(service *databaseservice.Service, resolver *credentials.Resolver, backups databaseservice.BackupStore, tasks *taskcenter.Service) *DatabaseHandler {
	return &DatabaseHandler{service: service, credentials: resolver, backups: backups, tasks: tasks}
}

func RegisterDatabaseRoutes(group *gin.RouterGroup, handler *DatabaseHandler) {
	group.GET(generated.GinPath("database.databases"), handler.ListDatabases)
	group.GET(generated.GinPath("database.users"), handler.ListUsers)
	group.GET(generated.GinPath("database.permissions"), handler.ListPermissions)
	group.POST(generated.GinPath("database.create"), handler.CreateDatabase)
	group.DELETE(generated.GinPath("database.delete"), handler.DeleteDatabase)
	group.POST(generated.GinPath("database.user.create"), handler.CreateUser)
	group.DELETE(generated.GinPath("database.user.delete"), handler.DeleteUser)
	group.PUT(generated.GinPath("database.user.password"), handler.UpdatePassword)
	group.POST(generated.GinPath("database.user.permissions"), handler.UpdatePermissions)
	group.POST(generated.GinPath("database.backup.create"), handler.CreateBackup)
	group.POST(generated.GinPath("database.restore"), handler.Restore)
	group.GET(generated.GinPath("database.backups"), handler.ListBackups)
	group.GET(generated.GinPath("database.backup.download"), handler.DownloadBackup)
	group.DELETE(generated.GinPath("database.backup.delete"), handler.DeleteBackup)
}

func (h *DatabaseHandler) actor(c *gin.Context) (hosts.User, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return hosts.User{}, false
	}
	if h == nil || h.service == nil || h.credentials == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "database service unavailable"})
		return hosts.User{}, false
	}
	return actor, true
}

func (h *DatabaseHandler) ListDatabases(c *gin.Context) {
	h.read(c, "list_databases", "")
}

func (h *DatabaseHandler) ListUsers(c *gin.Context) {
	h.read(c, "list_users", "")
}

func (h *DatabaseHandler) ListPermissions(c *gin.Context) {
	h.read(c, "list_permissions", c.Param("user"))
}

func (h *DatabaseHandler) read(c *gin.Context, action, user string) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	request, cleanup, err := h.requestFromQuery(c, action, user)
	if err != nil {
		h.writeError(c, err)
		return
	}
	defer cleanup()
	response, source, err := h.service.Execute(c.Request.Context(), actor, c.Param("hostId"), request)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "response": response, "source": source})
}

func (h *DatabaseHandler) CreateDatabase(c *gin.Context) { h.mutate(c, "create_database", "") }
func (h *DatabaseHandler) DeleteDatabase(c *gin.Context) {
	h.mutate(c, "delete_database", c.Param("database"))
}
func (h *DatabaseHandler) CreateUser(c *gin.Context) { h.mutate(c, "create_user", "") }
func (h *DatabaseHandler) DeleteUser(c *gin.Context) { h.mutate(c, "delete_user", c.Param("user")) }
func (h *DatabaseHandler) UpdatePassword(c *gin.Context) {
	h.mutate(c, "update_user_password", c.Param("user"))
}
func (h *DatabaseHandler) UpdatePermissions(c *gin.Context) {
	var input generated.V8DatabaseRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid database request"})
		return
	}
	if strings.EqualFold(input.Action, "revoke") {
		h.mutateWithInput(c, "revoke", c.Param("user"), input)
		return
	}
	h.mutateWithInput(c, "grant", c.Param("user"), input)
}

func (h *DatabaseHandler) mutate(c *gin.Context, action, pathValue string) {
	var input generated.V8DatabaseRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid database request"})
		return
	}
	h.mutateWithInput(c, action, pathValue, input)
}

func (h *DatabaseHandler) mutateWithInput(c *gin.Context, action, pathValue string, input generated.V8DatabaseRequest) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	if input.Engine == "" {
		input.Engine = c.Query("engine")
	}
	if input.CredentialId == "" {
		input.CredentialId = c.Query("credentialId")
	}
	if input.Port == 0 {
		input.Port = intValue(c.Query("port"), 3306)
	}
	request, cleanup, err := h.requestFromInput(c.Request.Context(), input, action, pathValue)
	if err != nil {
		h.writeError(c, err)
		return
	}
	defer cleanup()
	response, source, task, err := h.execute(c, actor, c.Param("hostId"), action, request)
	if err != nil {
		if task.ID != "" {
			// Keep the task and any provider output visible when persistence of the
			// lifecycle transition fails. This prevents a client from interpreting
			// an operation with an unknown task state as a safe success/retry.
			c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "database operation result could not be recorded", "response": response, "source": source, "task": task})
			return
		}
		h.writeError(c, err)
		return
	}
	payload := gin.H{"success": true, "response": response, "source": source}
	if task.ID != "" {
		payload["task"] = task
	}
	if action == "backup" {
		checksum := extractSHA256(response.Output)
		if checksum == "" {
			c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "database backup checksum unavailable"})
			return
		}
		if h.backups != nil {
			item := databaseservice.Backup{ID: uuid.NewString(), HostID: c.Param("hostId"), Engine: databaseservice.NormalizeEngine(input.Engine), Database: input.Database, Path: request.BackupPath, SHA256: checksum, CreatedAt: time.Now().UTC()}
			if err := h.backups.Create(c.Request.Context(), item); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "database backup record could not be saved"})
				return
			}
			payload["backup"] = item
		}
	}
	c.JSON(http.StatusOK, payload)
}

func (h *DatabaseHandler) CreateBackup(c *gin.Context) { h.mutate(c, "backup", "") }

func (h *DatabaseHandler) Restore(c *gin.Context) {
	var input generated.V8DatabaseRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid database request"})
		return
	}
	if h.backups == nil || input.BackupId == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "backupId is required"})
		return
	}
	backup, err := h.backups.Get(c.Request.Context(), input.BackupId)
	if err != nil || backup.HostID != c.Param("hostId") || backup.Database != input.Database || databaseservice.NormalizeEngine(backup.Engine) != databaseservice.NormalizeEngine(input.Engine) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "database backup is invalid"})
		return
	}
	input.BackupPath, input.RestoreDatabase = backup.Path, valueOr(input.RestoreDatabase, input.Database)
	input.Action = "restore"
	inputConfirm := input.Confirm
	if !inputConfirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "restore confirmation is required"})
		return
	}
	h.mutateWithInput(c, "restore", "", input)
}

func (h *DatabaseHandler) ListBackups(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok || h.backups == nil {
		if h.backups == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "database backup service unavailable"})
		}
		return
	}
	if h.service.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "database host authorization unavailable"})
		return
	}
	if _, err := h.service.Hosts.AuthorizeHost(actor, c.Param("hostId")); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	items, err := h.backups.ListByHost(c.Request.Context(), c.Param("hostId"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "database backups unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "backups": items})
}

func (h *DatabaseHandler) DownloadBackup(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok || h.backups == nil {
		return
	}
	item, err := h.backups.Get(c.Request.Context(), c.Param("backupId"))
	if err != nil || item.HostID != c.Param("hostId") {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "database backup not found"})
		return
	}
	if h.service.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "database host authorization unavailable"})
		return
	}
	if _, err := h.service.Hosts.AuthorizeHost(actor, item.HostID); err != nil || !databaseservice.SafeBackupPath(item.Path, h.service.BackupRoots) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "database backup access denied"})
		return
	}
	file, err := os.Open(filepath.Clean(item.Path))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "database backup file not found"})
		return
	}
	defer file.Close()
	if !verifyFileChecksum(file, item.SHA256) {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "database backup verification failed"})
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "database backup unavailable"})
		return
	}
	info, err := file.Stat()
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "database backup not found"})
		return
	}
	c.Header("Content-Type", "application/sql")
	c.Header("Content-Disposition", `attachment; filename="`+item.ID+`.sql"`)
	http.ServeContent(c.Writer, c.Request, item.ID+".sql", info.ModTime(), file)
}

func (h *DatabaseHandler) DeleteBackup(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok || h.backups == nil {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	var input generated.V8DatabaseConfirm
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "delete confirmation is required"})
		return
	}
	item, err := h.backups.Get(c.Request.Context(), c.Param("backupId"))
	if err != nil || item.HostID != c.Param("hostId") {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "database backup not found"})
		return
	}
	if err := h.backups.Delete(c.Request.Context(), item.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "database backup could not be deleted"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *DatabaseHandler) requestFromQuery(c *gin.Context, action, user string) (protocol.DatabaseRequest, func(), error) {
	return h.requestFromInput(c.Request.Context(), generated.V8DatabaseRequest{Engine: c.Query("engine"), Port: intValue(c.Query("port"), 3306), CredentialId: c.Query("credentialId"), Database: c.Query("database"), User: user}, action, "")
}

func (h *DatabaseHandler) requestFromInput(ctx context.Context, input generated.V8DatabaseRequest, action, pathValue string) (protocol.DatabaseRequest, func(), error) {
	if h.credentials == nil {
		return protocol.DatabaseRequest{}, func() {}, databaseservice.ErrUnavailable
	}
	secret, err := h.credentials.Resolve(strings.TrimSpace(input.CredentialId))
	if err != nil {
		return protocol.DatabaseRequest{}, func() {}, err
	}
	request := protocol.DatabaseRequest{Action: action, Engine: databaseservice.NormalizeEngine(input.Engine), Port: input.Port, AdminUsername: secret.Username, AdminPassword: secret.Password, Database: valueOr(input.Database, pathValue), RestoreDatabase: input.RestoreDatabase, User: valueOr(input.User, pathValue), Permission: input.Permission, BackupPath: input.BackupPath, Confirm: input.Confirm}
	if request.Port == 0 {
		request.Port = 3306
	}
	cleanup := func() {}
	if input.Password != "" {
		request.Password = input.Password
	}
	if action == "backup" && request.BackupPath == "" {
		request.BackupPath = filepath.Join("/var/lib/server-panel/data/backups", "v8_db_"+uuid.NewString()+".sql")
	}
	if input.BackupId != "" && h.backups != nil && action == "restore" {
		backup, getErr := h.backups.Get(ctx, input.BackupId)
		if getErr == nil {
			request.BackupPath, request.ExpectedSHA256 = backup.Path, backup.SHA256
		}
	}
	return request, cleanup, nil
}

func (h *DatabaseHandler) execute(c *gin.Context, actor hosts.User, hostID, action string, request protocol.DatabaseRequest) (protocol.DatabaseResponse, string, taskcenter.Task, error) {
	var task taskcenter.Task
	if h.tasks != nil {
		created, err := h.tasks.Create(c.Request.Context(), taskcenter.Task{ID: uuid.NewString(), UserID: actor.ID, Source: taskcenter.SourceDatabase, HostID: hostID, Name: "Database " + action})
		if err != nil {
			return protocol.DatabaseResponse{}, "", task, err
		}
		task = created
		running, err := h.tasks.Transition(c.Request.Context(), actor.ID, actor.Role, task.ID, taskcenter.Running, "database operation running")
		if err != nil {
			// Do not execute a mutating database operation while its durable task
			// is still queued. Best-effort failure recording keeps the task honest.
			_, _ = h.tasks.Transition(c.Request.Context(), actor.ID, actor.Role, task.ID, taskcenter.Failed, "database operation could not start")
			return protocol.DatabaseResponse{}, "", task, fmt.Errorf("database task could not start: %w", err)
		}
		task = running
	}
	response, source, err := h.service.Execute(c.Request.Context(), actor, hostID, request)
	if h.tasks != nil && task.ID != "" {
		status := taskcenter.Success
		message := "database operation completed"
		if err != nil {
			status, message = taskcenter.Failed, "database operation failed"
		}
		updated, transitionErr := h.tasks.Transition(c.Request.Context(), actor.ID, actor.Role, task.ID, status, message)
		if transitionErr != nil {
			return response, source, task, fmt.Errorf("database task state could not be recorded: %w", transitionErr)
		}
		task = updated
	}
	return response, source, task, err
}

func (h *DatabaseHandler) writeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, hosts.ErrDenied), errors.Is(err, databaseservice.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
	case errors.Is(err, databaseservice.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid database request"})
	case errors.Is(err, databaseservice.ErrNotInstalled):
		c.JSON(http.StatusFailedDependency, gin.H{"success": false, "message": "selected database engine is not installed on the target host"})
	case errors.Is(err, databaseservice.ErrUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "database access unavailable"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "database operation unavailable"})
	}
}

func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	return strings.TrimSpace(fallback)
}
func intValue(value string, fallback int) int {
	var n int
	if _, err := fmt.Sscanf(value, "%d", &n); err != nil || n == 0 {
		return fallback
	}
	return n
}

func extractSHA256(value string) string {
	for _, field := range strings.Fields(value) {
		field = strings.TrimPrefix(field, "sha256=")
		if len(field) == 64 {
			if _, err := hex.DecodeString(field); err == nil {
				return strings.ToLower(field)
			}
		}
	}
	return ""
}

func verifyFileChecksum(file *os.File, expected string) bool {
	if len(expected) != 64 {
		return false
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return false
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return false
	}
	return strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), expected)
}
