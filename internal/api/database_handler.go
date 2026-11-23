package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// DatabaseHandler is the V8 database transport. It invokes the database
// domain service directly and never forwards a request through the legacy
// HTTP mux.
type databaseService interface {
	Execute(context.Context, hosts.User, string, protocol.DatabaseRequest) (protocol.DatabaseResponse, string, error)
	SaveBackup(context.Context, databaseservice.Backup) error
	GetBackup(context.Context, hosts.User, string, string) (databaseservice.Backup, error)
	ListBackups(context.Context, hosts.User, string) ([]databaseservice.Backup, error)
	DeleteBackup(context.Context, hosts.User, string, string) error
}

type DatabaseHandler struct {
	connectionStore settings.Store
	service         databaseService
	credentials     *credentials.Resolver
	backups         databaseservice.BackupStore
	tasks           *taskcenter.Service
	// recovery keeps a recovery point before a database delete (LA7).
	recovery *recovery.Service
}

func NewDatabaseHandler(service *databaseservice.Service, resolver *credentials.Resolver, backups databaseservice.BackupStore, tasks *taskcenter.Service) *DatabaseHandler {
	if service != nil && service.Backups == nil {
		service.SetBackupStore(backups)
	}
	handler := &DatabaseHandler{credentials: resolver, backups: backups, tasks: tasks}
	if service != nil {
		handler.service = service
	}
	return handler
}

func RegisterDatabaseRoutes(group *gin.RouterGroup, handler *DatabaseHandler) {
	group.GET(generated.GinPath("database.connection"), handler.Connection)
	group.PUT(generated.GinPath("database.connection.save"), handler.Connection)
	group.POST(generated.GinPath("database.data"), handler.Data)
	group.POST(generated.GinPath("database.sql"), handler.SQL)
	group.POST(generated.GinPath("database.connection.test"), handler.TestConnection)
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
	group.GET(generated.GinPath("database.ops"), handler.OpsRead)
	group.POST(generated.GinPath("database.ops.run"), handler.OpsRun)
}

// Data exposes closed table/row operations; values are not accepted as SQL.
func (h *DatabaseHandler) Data(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	action := "data_" + c.Param("action")
	if !databaseservice.RowAction(action) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "unknown table operation"})
		return
	}
	if databaseservice.RowWrite(action) && actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	var input generated.V8DatabaseDataRequest
	if c.ShouldBindJSON(&input) != nil {
		h.writeError(c, databaseservice.ErrInvalid)
		return
	}
	request, cleanup, err := h.requestFromInput(c.Request.Context(), actor, generated.V8DatabaseRequest{Engine: input.Engine, Port: input.Port, CredentialId: input.CredentialId, Database: input.Database, Confirm: input.Confirm}, action, "")
	if err != nil {
		h.writeError(c, err)
		return
	}
	defer cleanup()
	request.Table, request.Limit, request.Offset = input.Table, input.Limit, input.Offset
	request.TableSearch, request.TableMatch = input.TableSearch, input.TableMatch
	for _, pair := range []struct {
		source any
		target *map[string]*string
	}{{input.Filters, &request.Filters}, {input.Values, &request.Values}, {input.Key, &request.Key}, {input.Original, &request.Original}} {
		encoded, e := json.Marshal(pair.source)
		if e != nil || json.Unmarshal(encoded, pair.target) != nil {
			h.writeError(c, databaseservice.ErrInvalid)
			return
		}
	}
	if err = databaseservice.ValidateRequest(request, nil); err != nil {
		h.writeError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	c.Request = c.Request.WithContext(ctx)
	var response protocol.DatabaseResponse
	var source string
	if databaseservice.RowWrite(action) {
		response, source, _, err = h.execute(c, actor, c.Param("hostId"), action, request)
	} else {
		response, source, err = h.service.Execute(ctx, actor, c.Param("hostId"), request)
	}
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "response": response, "source": source})
}

// SQL runs one statement from the SQL editor. Admins only: it is a real SQL
// channel with the stored database credential. Reads run in a read-only
// session; anything else is confirmed and recorded as a task.
func (h *DatabaseHandler) SQL(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	var input generated.V8DatabaseSQLRequest
	if c.ShouldBindJSON(&input) != nil {
		h.writeError(c, databaseservice.ErrInvalid)
		return
	}
	c.Set(databaseCredentialKey, strings.TrimSpace(input.CredentialId))
	request, cleanup, err := h.requestFromInput(c.Request.Context(), actor, generated.V8DatabaseRequest{Engine: input.Engine, Port: input.Port, CredentialId: input.CredentialId, Database: input.Database, Confirm: input.Confirm}, databaseservice.SQLAction, "")
	if err != nil {
		h.writeError(c, err)
		return
	}
	defer cleanup()
	request.SQL, request.ReadOnly = input.Sql, input.ReadOnly
	if err = databaseservice.ValidateRequest(request, nil); err != nil {
		h.writeError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 40*time.Second)
	defer cancel()
	c.Request = c.Request.WithContext(ctx)
	started := time.Now()
	var response protocol.DatabaseResponse
	var source string
	if request.ReadOnly {
		response, source, err = h.service.Execute(ctx, actor, c.Param("hostId"), request)
	} else {
		response, source, _, err = h.execute(c, actor, c.Param("hostId"), databaseservice.SQLAction, request)
	}
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "response": response, "source": source, "milliseconds": time.Since(started).Milliseconds()})
}

// TestConnection checks request-scoped credentials through the same authorized
// database executor as normal reads. Nothing is persisted and no task is
// created; an unsuccessful probe cannot damage another module's credentials.
func (h *DatabaseHandler) TestConnection(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if actor.Role != "admin" && actor.Role != "member" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "database connection test denied"})
		return
	}
	var input generated.V8DatabaseConnectionTestRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid database connection request"})
		return
	}
	port := input.Port
	if port == 0 {
		port = databasePort(input.Engine)
	}
	request := protocol.DatabaseRequest{Action: "list_databases", Engine: databaseservice.NormalizeEngine(input.Engine), Port: port, AdminUsername: strings.TrimSpace(input.Username), AdminPassword: input.Password}
	if !databaseservice.SafePassword(input.Password) || databaseservice.ValidateRequest(request, nil) != nil {
		h.writeError(c, databaseservice.ErrInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	response, source, err := h.service.Execute(ctx, actor, c.Param("hostId"), request)
	if err != nil {
		h.writeError(c, err)
		return
	}
	if !response.Success {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "database connection test failed"})
		return
	}
	// Do not return raw command output, connection secrets, or discovered data.
	c.JSON(http.StatusOK, gin.H{"success": true, "response": gin.H{}, "source": source})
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
	request, cleanup, err := h.requestFromQuery(c, actor, action, user)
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

// OpsRead serves the read-only operations views (overview, processes,
// tables); OpsRun the confirmed ones (kill, optimize, analyze, check), which
// are admin-only and recorded as tasks like every other mutation.
func (h *DatabaseHandler) OpsRead(c *gin.Context) {
	switch op := c.Param("op"); op {
	case "overview", "processes", "tables":
		h.read(c, "ops_"+op, "")
	default:
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "unknown database operation"})
	}
}

func (h *DatabaseHandler) OpsRun(c *gin.Context) {
	switch op := c.Param("op"); op {
	case "kill", "optimize", "analyze", "check":
		h.mutate(c, "ops_"+op, "")
	default:
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "unknown database operation"})
	}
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
		input.Port = intValue(c.Query("port"), databasePort(input.Engine))
	}
	c.Set(databaseCredentialKey, strings.TrimSpace(input.CredentialId))
	request, cleanup, err := h.requestFromInput(c.Request.Context(), actor, input, action, pathValue)
	if err != nil {
		h.writeError(c, err)
		return
	}
	defer cleanup()
	response, source, task, err := h.execute(c, actor, c.Param("hostId"), action, request)
	if err != nil {
		if task.ID != "" && errors.Is(err, errDatabaseTaskNotRecorded) {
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
			item := databaseservice.Backup{ID: uuid.NewString(), HostID: c.Param("hostId"), Engine: databaseservice.NormalizeEngine(input.Engine), Database: input.Database, Path: firstNonEmptyString(backupPathFrom(response.Output), request.BackupPath), SHA256: checksum, CreatedAt: time.Now().UTC()}
			if err := h.service.SaveBackup(c.Request.Context(), item); err != nil {
				attachCause(c, err)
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
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	backup, err := h.service.GetBackup(c.Request.Context(), actor, c.Param("hostId"), input.BackupId)
	if err != nil || backup.Database != input.Database || databaseservice.NormalizeEngine(backup.Engine) != databaseservice.NormalizeEngine(input.Engine) {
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
	if !ok || h.service == nil {
		if h.backups == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "database backup service unavailable"})
		}
		return
	}
	items, err := h.service.ListBackups(c.Request.Context(), actor, c.Param("hostId"))
	if err != nil {
		if errors.Is(err, databaseservice.ErrDenied) {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
			return
		}
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "database backups unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "backups": items})
}

func (h *DatabaseHandler) DownloadBackup(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok || h.service == nil {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	item, err := h.service.GetBackup(c.Request.Context(), actor, c.Param("hostId"), c.Param("backupId"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "database backup not found"})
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
		attachCause(c, err)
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
	if !ok || h.service == nil {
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
	if err := h.service.DeleteBackup(c.Request.Context(), actor, c.Param("hostId"), c.Param("backupId")); err != nil {
		if errors.Is(err, databaseservice.ErrDenied) {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "database backup access denied"})
			return
		}
		if errors.Is(err, databaseservice.ErrBackupNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "database backup not found"})
			return
		}
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "database backup could not be deleted"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *DatabaseHandler) requestFromQuery(c *gin.Context, actor hosts.User, action, user string) (protocol.DatabaseRequest, func(), error) {
	engine := c.Query("engine")
	return h.requestFromInput(c.Request.Context(), actor, generated.V8DatabaseRequest{Engine: engine, Port: intValue(c.Query("port"), databasePort(engine)), CredentialId: c.Query("credentialId"), Database: c.Query("database"), User: user}, action, "")
}

func (h *DatabaseHandler) requestFromInput(ctx context.Context, actor hosts.User, input generated.V8DatabaseRequest, action, pathValue string) (protocol.DatabaseRequest, func(), error) {
	if h.credentials == nil {
		return protocol.DatabaseRequest{}, func() {}, databaseservice.ErrUnavailable
	}
	if strings.TrimSpace(input.CredentialId) == "" {
		// A request without a credential is the caller's mistake (400), not
		// an unexplained server failure (502).
		return protocol.DatabaseRequest{}, func() {}, databaseservice.ErrInvalid
	}
	secret, err := h.credentials.ResolveForUser(strings.TrimSpace(input.CredentialId), actor.ID, actor.Role)
	if err != nil {
		if errors.Is(err, credentials.ErrNotFound) {
			return protocol.DatabaseRequest{}, func() {}, databaseservice.ErrDenied
		}
		return protocol.DatabaseRequest{}, func() {}, err
	}
	request := protocol.DatabaseRequest{Action: action, Engine: databaseservice.NormalizeEngine(input.Engine), Port: input.Port, AdminUsername: secret.Username, AdminPassword: secret.Password, Database: valueOr(input.Database, pathValue), RestoreDatabase: input.RestoreDatabase, User: valueOr(input.User, pathValue), Permission: input.Permission, BackupPath: input.BackupPath, Target: input.Target, Confirm: input.Confirm}
	if request.Port == 0 {
		request.Port = databasePort(request.Engine)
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
	done, err := h.protectDatabase(c, actor, hostID, action, request)
	if err != nil {
		return protocol.DatabaseResponse{}, "", taskcenter.Task{}, err
	}
	response, source, task, err := h.executeTask(c, actor, hostID, action, request)
	if err == nil && !response.Success && response.Error != "" {
		done(errors.New(response.Error))
	} else {
		done(err)
	}
	return response, source, task, err
}

func (h *DatabaseHandler) executeTask(c *gin.Context, actor hosts.User, hostID, action string, request protocol.DatabaseRequest) (protocol.DatabaseResponse, string, taskcenter.Task, error) {
	var task taskcenter.Task
	if h.tasks != nil {
		created, err := h.tasks.Create(c.Request.Context(), taskcenter.Task{ID: uuid.NewString(), UserID: actor.ID, Source: taskcenter.SourceDatabase, HostID: hostID, Name: databaseTaskName(action, request)})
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
			status, message = taskcenter.Failed, "数据库操作失败："+databaseFailureReason(err)
		} else if !response.Success {
			reason := strings.TrimSpace(response.Error)
			if reason == "" {
				reason = "数据库操作未成功"
			}
			status, message = taskcenter.Failed, "数据库操作失败："+reason
		}
		transitionCtx, transitionCancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 10*time.Second)
		updated, transitionErr := h.tasks.Transition(transitionCtx, actor.ID, actor.Role, task.ID, status, message)
		transitionCancel()
		if transitionErr != nil {
			return response, source, task, fmt.Errorf("%w: %w", errDatabaseTaskNotRecorded, transitionErr)
		}
		task = updated
	}
	return response, source, task, err
}

func (h *DatabaseHandler) writeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "database request timed out; refresh data before retrying changes"})
	case errors.Is(err, agenttunnel.ErrOffline), errors.Is(err, agenttunnel.ErrSession):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "database agent connection interrupted; reconnect and refresh data before retrying changes"})
	case errors.Is(err, databaseservice.ErrValueRejected):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, databaseservice.ErrSQLRejected), errors.Is(err, databaseservice.ErrSQLFailed):
		message := "数据库拒绝了这条语句"
		if _, reason, ok := strings.Cut(err.Error(), ": "); ok && reason != "" {
			message = reason
		}
		c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "message": message})
	case errors.Is(err, databaseservice.ErrSQLUnsupported):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这台主机的 Agent 版本较旧，升级 Agent 后才能使用 SQL 编辑器"})
	case errors.Is(err, databaseservice.ErrAuthentication):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "message": "数据库认证失败：所选凭据的用户名或密码不对，或这个账号不允许从本机登录。请在凭据中填写正确的管理账号（root 没有密码时通常只能用本机 socket 登录，Agent 已自动尝试过 socket）"})
	case errors.Is(err, databaseservice.ErrConnection):
		c.JSON(http.StatusFailedDependency, gin.H{"success": false, "message": "连不上数据库：127.0.0.1 上的端口没有监听，也没找到本机 socket。请确认数据库正在运行，并核对所选引擎和端口"})
	case errors.Is(err, databaseservice.ErrRowsUnsupported), errors.Is(err, databaseservice.ErrRowConflict):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, databaseservice.ErrResultTooLarge):
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, hosts.ErrDenied), errors.Is(err, databaseservice.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
	case errors.Is(err, databaseservice.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid database request"})
	case errors.Is(err, databaseservice.ErrNotInstalled):
		c.JSON(http.StatusFailedDependency, gin.H{"success": false, "message": "selected database engine is not installed on the target host"})
	case errors.Is(err, databaseservice.ErrUnavailable):
		message := "database access unavailable"
		if _, reason, ok := strings.Cut(err.Error(), ": "); ok && reason != "" {
			message = "数据库返回错误：" + reason
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": message})
	case strings.HasPrefix(err.Error(), "database backup "):
		// The Agent's own backup failures carry a path and an OS error.
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "数据库备份失败：" + err.Error()})
	default:
		// The remote text is not echoed: it can repeat what the request
		// carried. Unrecognised failures say where to look instead.
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "数据库操作失败，原因未能识别。请确认主机 Agent 在线、所选引擎与端口正确，并查看面板审计日志中这次操作的记录"})
	}
}

// databaseTaskName is the task list's title for a database action.
func databaseTaskName(action string, request protocol.DatabaseRequest) string {
	verbs := map[string]string{
		"create_database": "创建数据库", "delete_database": "删除数据库", "create_user": "创建数据库用户", "delete_user": "删除数据库用户",
		"update_user_password": "修改数据库用户密码", "grant": "授予数据库权限", "revoke": "撤销数据库权限", "backup": "备份数据库", "restore": "恢复数据库",
		"ops_kill": "结束数据库连接", "ops_optimize": "优化数据表", "ops_analyze": "分析数据表", "ops_check": "检查数据表",
		"data_insert": "新增数据行", "data_update": "修改数据行", "data_delete": "删除数据行",
		"sql_run": "执行 SQL",
	}
	name := verbs[action]
	if name == "" {
		name = "数据库操作 " + action
	}
	var parts []string
	if request.Database != "" {
		parts = append(parts, request.Database)
	}
	if request.Table != "" {
		parts = append(parts, request.Table)
	}
	if request.Target != "" && action != "ops_kill" {
		parts = append(parts, request.Target)
	}
	if request.User != "" && (strings.Contains(action, "user") || action == "grant" || action == "revoke") {
		parts = append(parts, "用户 "+request.User)
	}
	if len(parts) > 0 {
		name += " " + strings.Join(parts, ".")
	}
	return name
}

// databaseFailureReason says in words why a database action failed, using
// only fixed classifications and the database's own first error line.
func databaseFailureReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "执行超时"
	case errors.Is(err, agenttunnel.ErrOffline), errors.Is(err, agenttunnel.ErrSession):
		return "连接失败：主机 Agent 离线或连接中断"
	case errors.Is(err, databaseservice.ErrAuthentication):
		return "认证失败：用户名或密码不对（Access denied）"
	case errors.Is(err, databaseservice.ErrConnection):
		return "连接失败：数据库没有运行或端口不对（connection refused）"
	case errors.Is(err, databaseservice.ErrValueRejected):
		return "数据库拒绝了字段值：检查类型、必填字段和唯一键"
	case errors.Is(err, databaseservice.ErrRowConflict):
		return "数据已变化或不存在，请刷新后重试"
	case errors.Is(err, databaseservice.ErrSQLFailed), errors.Is(err, databaseservice.ErrSQLRejected):
		if _, reason, ok := strings.Cut(err.Error(), ": "); ok && reason != "" {
			return reason
		}
		return "数据库拒绝了这条语句"
	case errors.Is(err, hosts.ErrDenied), errors.Is(err, databaseservice.ErrDenied):
		return "权限不足：没有这台主机的操作权限"
	case errors.Is(err, databaseservice.ErrInvalid):
		return "请求参数不合法"
	case errors.Is(err, databaseservice.ErrNotInstalled):
		return "主机上没有安装所选的数据库"
	case errors.Is(err, databaseservice.ErrUnavailable):
		if _, reason, ok := strings.Cut(err.Error(), ": "); ok && reason != "" {
			return reason
		}
		return "数据库不可用"
	}
	return "原因未能识别"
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

func databasePort(engine string) int {
	if databaseservice.NormalizeEngine(engine) == "postgresql" {
		return 5432
	}
	return 3306
}

// errDatabaseTaskNotRecorded: the operation ran but its task state could not
// be saved.
var errDatabaseTaskNotRecorded = errors.New("database task state could not be recorded")

// backupPathFrom is the path an Agent reports it wrote a backup to.
func backupPathFrom(output string) string {
	for _, field := range strings.Fields(output) {
		if path, ok := strings.CutPrefix(field, "path="); ok && strings.HasPrefix(path, "/") {
			return path
		}
	}
	return ""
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
