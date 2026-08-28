package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

type databaseInput struct {
	Action          string `json:"action"`
	Engine          string `json:"engine"`
	Port            int    `json:"port"`
	CredentialID    string `json:"credentialId"`
	Database        string `json:"database"`
	RestoreDatabase string `json:"restoreDatabase"`
	User            string `json:"user"`
	Permission      string `json:"permission"`
	Password        string `json:"password"`
	BackupPath      string `json:"backupPath"`
	BackupID        string `json:"backupId"`
	Confirm         bool   `json:"confirm"`
}

func (s *Server) databaseAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.DatabaseService == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "database center unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/hosts/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] != "database" || len(parts) > 5 {
		writeAPIError(writer, http.StatusBadRequest, "invalid database path")
		return
	}
	hostID := parts[0]
	if len(parts) == 2 && request.Method == http.MethodPost {
		// Preserve the existing Linux tools status contract while exposing the
		// product database API below it.
		var raw map[string]any
		if !decodeAgentRequest(writer, request, &raw) {
			return
		}
		if area, _ := raw["area"].(string); strings.EqualFold(area, "database") {
			if action, _ := raw["action"].(string); strings.EqualFold(action, "status") {
				s.databaseLegacyStatus(writer, request, user, hostID)
				return
			}
		}
		input := databaseInput{}
		body, _ := json.Marshal(raw)
		if json.Unmarshal(body, &input) != nil {
			writeAPIError(writer, http.StatusBadRequest, "invalid database request")
			return
		}
		s.databaseMutate(writer, request, user, hostID, input)
		return
	}
	if len(parts) == 2 && request.Method == http.MethodGet {
		action := strings.ToLower(strings.TrimSpace(request.URL.Query().Get("action")))
		if action == "size" {
			input := databaseInput{Action: action, Engine: request.URL.Query().Get("engine"), Database: request.URL.Query().Get("database"), Port: queryInt(request, "port", 3306), CredentialID: request.URL.Query().Get("credentialId")}
			s.databaseRead(writer, request, user, hostID, input)
			return
		}
		input := databaseInput{Action: "list_databases", Engine: request.URL.Query().Get("engine"), Port: queryInt(request, "port", 3306), CredentialID: request.URL.Query().Get("credentialId")}
		s.databaseRead(writer, request, user, hostID, input)
		return
	}
	if len(parts) < 3 {
		writeAPIError(writer, http.StatusBadRequest, "invalid database endpoint")
		return
	}
	resource := parts[2]
	if resource == "backups" && len(parts) == 4 {
		if request.Method != http.MethodDelete || user.Role != "admin" || s.services.DatabaseBackups == nil {
			writeAPIError(writer, http.StatusForbidden, "admin access required")
			return
		}
		backup, getErr := s.services.DatabaseBackups.Get(request.Context(), parts[3])
		if getErr != nil || backup.HostID != hostID {
			writeAPIError(writer, http.StatusNotFound, "database backup not found")
			return
		}
		if err := s.services.DatabaseBackups.Delete(request.Context(), parts[3]); err != nil {
			writeAPIError(writer, http.StatusNotFound, "database backup not found")
			return
		}
		s.recordAudit(request.Context(), user, "database.backup.delete", hostID, parts[3], "success", "database backup deleted")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
		return
	}
	if resource == "databases" {
		if len(parts) == 3 && request.Method == http.MethodGet {
			s.databaseRead(writer, request, user, hostID, databaseInput{Action: "list_databases", Engine: request.URL.Query().Get("engine"), Port: queryInt(request, "port", 3306), CredentialID: request.URL.Query().Get("credentialId")})
			return
		}
		if len(parts) == 3 && request.Method == http.MethodPost {
			var input databaseInput
			if !decodeAgentRequest(writer, request, &input) {
				return
			}
			input.Action = "create_database"
			s.databaseMutate(writer, request, user, hostID, input)
			return
		}
		if len(parts) == 4 && request.Method == http.MethodDelete {
			s.databaseMutate(writer, request, user, hostID, databaseInput{Action: "delete_database", Database: parts[3], Engine: request.URL.Query().Get("engine"), Port: queryInt(request, "port", 3306), CredentialID: request.URL.Query().Get("credentialId"), Confirm: true})
			return
		}
	}
	if resource == "users" {
		if len(parts) == 3 && request.Method == http.MethodGet {
			s.databaseRead(writer, request, user, hostID, databaseInput{Action: "list_users", Engine: request.URL.Query().Get("engine"), Port: queryInt(request, "port", 3306), CredentialID: request.URL.Query().Get("credentialId")})
			return
		}
		if len(parts) == 3 && request.Method == http.MethodPost {
			var input databaseInput
			if !decodeAgentRequest(writer, request, &input) {
				return
			}
			input.Action = "create_user"
			s.databaseMutate(writer, request, user, hostID, input)
			return
		}
		if len(parts) == 4 && request.Method == http.MethodDelete {
			s.databaseMutate(writer, request, user, hostID, databaseInput{Action: "delete_user", User: parts[3], Engine: request.URL.Query().Get("engine"), Port: queryInt(request, "port", 3306), CredentialID: request.URL.Query().Get("credentialId"), Confirm: true})
			return
		}
		if len(parts) == 5 && parts[4] == "password" && request.Method == http.MethodPut {
			var input databaseInput
			if !decodeAgentRequest(writer, request, &input) {
				return
			}
			input.Action, input.User = "update_user_password", parts[3]
			s.databaseMutate(writer, request, user, hostID, input)
			return
		}
		if len(parts) == 5 && parts[4] == "permissions" {
			if request.Method == http.MethodGet {
				s.databaseRead(writer, request, user, hostID, databaseInput{Action: "list_permissions", User: parts[3], Engine: request.URL.Query().Get("engine"), Port: queryInt(request, "port", 3306), CredentialID: request.URL.Query().Get("credentialId")})
				return
			}
			if request.Method == http.MethodPost {
				var input databaseInput
				if !decodeAgentRequest(writer, request, &input) {
					return
				}
				input.User = parts[3]
				if input.Action != "grant" && input.Action != "revoke" {
					writeAPIError(writer, http.StatusBadRequest, "permission action is invalid")
					return
				}
				s.databaseMutate(writer, request, user, hostID, input)
				return
			}
		}
	}
	if resource == "backup" && len(parts) == 3 && request.Method == http.MethodPost {
		var input databaseInput
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		input.Action = "backup"
		s.databaseMutate(writer, request, user, hostID, input)
		return
	}
	if resource == "restore" && len(parts) == 3 && request.Method == http.MethodPost {
		var input databaseInput
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		input.Action = "restore"
		s.databaseMutate(writer, request, user, hostID, input)
		return
	}
	writeAPIError(writer, http.StatusMethodNotAllowed, "database method not allowed")
}

func (s *Server) databaseLegacyStatus(writer http.ResponseWriter, request *http.Request, user auth.User, hostID string) {
	if s.services.Operations == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "database status unavailable")
		return
	}
	result, err := s.services.Operations.Run(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID, protocol.OperationRequest{Area: "database", Action: "status"})
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "database status unavailable")
		return
	}
	s.recordAudit(request.Context(), user, "database.status", hostID, "", "success", "database status viewed")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "output": result.Output, "source": result.Source})
}

func (s *Server) databaseRead(writer http.ResponseWriter, request *http.Request, user auth.User, hostID string, input databaseInput) {
	dbRequest, cleanup, err := s.prepareDatabaseRequest(input)
	if err != nil {
		writeAPIError(writer, http.StatusBadRequest, "database credential is required")
		return
	}
	defer cleanup()
	response, mode, err := s.services.DatabaseService.Execute(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID, dbRequest)
	if err != nil {
		s.writeDatabaseError(writer, err)
		return
	}
	action := "database." + strings.TrimSpace(input.Action)
	s.recordAudit(request.Context(), user, action, hostID, "", "success", "database data viewed (mode="+mode+")")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "response": response, "source": mode})
}

func (s *Server) databaseMutate(writer http.ResponseWriter, request *http.Request, user auth.User, hostID string, input databaseInput) {
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	if input.Action == "backup" && strings.TrimSpace(input.BackupPath) == "" {
		input.BackupPath = "/var/lib/server-panel/data/backups/v7_accept_db_" + uuid.NewString() + ".sql"
	}
	dbRequest, cleanup, err := s.prepareDatabaseRequest(input)
	if err != nil {
		writeAPIError(writer, http.StatusBadRequest, "database credential or request is invalid")
		return
	}
	defer cleanup()
	if input.Action == "restore" {
		if s.services.DatabaseBackups == nil || input.BackupID == "" {
			writeAPIError(writer, http.StatusBadRequest, "backupId is required")
			return
		}
		backup, backupErr := s.services.DatabaseBackups.Get(request.Context(), input.BackupID)
		if backupErr != nil || backup.HostID != hostID || backup.Database != input.Database || databaseservice.NormalizeEngine(backup.Engine) != databaseservice.NormalizeEngine(input.Engine) {
			writeAPIError(writer, http.StatusBadRequest, "database backup is invalid")
			return
		}
		dbRequest.BackupPath, dbRequest.ExpectedSHA256 = backup.Path, backup.SHA256
	}
	if s.services.TaskCenter == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "task center unavailable")
		return
	}
	source := map[string]any{"hostId": hostID, "action": input.Action, "engine": input.Engine, "database": input.Database, "user": input.User, "credentialId": input.CredentialID, "backupId": input.BackupID, "port": input.Port}
	sourceBytes, _ := json.Marshal(source)
	task, err := s.services.TaskCenter.Create(request.Context(), taskcenter.Task{ID: uuid.NewString(), UserID: user.ID, Source: taskcenter.SourceDatabase, SourceID: string(sourceBytes), HostID: hostID, Name: "Database " + input.Action})
	if err != nil {
		writeAPIError(writer, http.StatusBadRequest, "database task could not be created")
		return
	}
	s.recordAudit(request.Context(), user, "database.task.queued", hostID, input.Database, "success", "database task queued")
	task, err = s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, task.ID, taskcenter.Running, "database operation running")
	if err != nil {
		writeAPIError(writer, http.StatusInternalServerError, "database task could not enter running state")
		return
	}
	response, mode, executeErr := s.services.DatabaseService.Execute(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID, dbRequest)
	if executeErr != nil {
		failed, transitionErr := s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, task.ID, taskcenter.Failed, "database operation failed")
		if transitionErr != nil {
			writeAPIError(writer, http.StatusInternalServerError, "database task failure state could not be persisted")
			return
		}
		_ = s.services.TaskCenter.AddLog(request.Context(), user.ID, user.Role, task.ID, "error", "database operation failed")
		s.recordAudit(request.Context(), user, databaseAuditAction(input.Action), hostID, input.Database, "failed", "database operation failed")
		writeHostJSON(writer, http.StatusBadGateway, map[string]any{"success": false, "task": failed})
		return
	}
	completed, transitionErr := s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, task.ID, taskcenter.Success, "database operation completed (mode="+mode+")")
	if transitionErr != nil {
		writeAPIError(writer, http.StatusInternalServerError, "database task success state could not be persisted")
		return
	}
	_ = s.services.TaskCenter.AddLog(request.Context(), user.ID, user.Role, task.ID, "info", "database operation completed")
	s.recordAudit(request.Context(), user, databaseAuditAction(input.Action), hostID, input.Database, "success", "database operation completed (mode="+mode+")")
	if input.Action == "backup" && s.services.DatabaseBackups != nil {
		sha := extractSHA256(response.Output)
		if sha == "" {
			sha = response.Output
		}
		if !isHexSHA256(sha) {
			writeAPIError(writer, http.StatusBadGateway, "database backup checksum unavailable")
			return
		}
		backup := databaseservice.Backup{ID: uuid.NewString(), HostID: hostID, Engine: databaseservice.NormalizeEngine(input.Engine), Database: input.Database, Path: input.BackupPath, SHA256: sha, CreatedAt: time.Now().UTC()}
		if err := s.services.DatabaseBackups.Create(request.Context(), backup); err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "database backup record could not be saved")
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "task": completed, "backup": map[string]any{"id": backup.ID, "sha256": backup.SHA256, "createdAt": backup.CreatedAt}})
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "task": completed, "response": response, "source": mode})
}

func (s *Server) prepareDatabaseRequest(input databaseInput) (protocol.DatabaseRequest, func(), error) {
	request := protocol.DatabaseRequest{Action: strings.ToLower(strings.TrimSpace(input.Action)), Engine: databaseservice.NormalizeEngine(input.Engine), Port: input.Port, Database: strings.TrimSpace(input.Database), RestoreDatabase: strings.TrimSpace(input.RestoreDatabase), User: strings.TrimSpace(input.User), Permission: strings.TrimSpace(input.Permission), BackupPath: strings.TrimSpace(input.BackupPath), Confirm: input.Confirm}
	if request.Port == 0 {
		request.Port = 3306
	}
	secret, err := s.services.DatabaseService.ResolveCredential(input.CredentialID)
	if err != nil {
		return protocol.DatabaseRequest{}, func() {}, err
	}
	request.AdminUsername, request.AdminPassword = secret.Username, secret.Password
	cleanup := func() {}
	if input.Password != "" {
		id := "database-user-" + uuid.NewString()
		if _, err := s.services.Credentials.Store(id, request.User, input.Password, ""); err != nil {
			return protocol.DatabaseRequest{}, func() {}, err
		}
		request.Password = input.Password
		cleanup = func() { _ = s.services.Credentials.Delete(id) }
	}
	return request, cleanup, nil
}

func databaseAuditAction(action string) string {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "create_user":
		return "database.user.create"
	case "delete_user":
		return "database.user.delete"
	case "grant":
		return "database.user.grant"
	case "revoke":
		return "database.user.revoke"
	default:
		return "database." + strings.ToLower(strings.TrimSpace(action))
	}
}

func extractSHA256(value string) string {
	for _, field := range strings.Fields(value) {
		if strings.HasPrefix(field, "sha256=") && len(strings.TrimPrefix(field, "sha256=")) == 64 {
			return strings.TrimPrefix(field, "sha256=")
		}
		if len(field) == 64 && isHexSHA256(field) {
			return strings.ToLower(field)
		}
	}
	return ""
}

func isHexSHA256(value string) bool {
	for _, char := range strings.ToLower(value) {
		if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'f') {
			return false
		}
	}
	return len(value) == 64
}

func (s *Server) writeDatabaseError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, hosts.ErrDenied), errors.Is(err, databaseservice.ErrDenied):
		writeAPIError(writer, http.StatusForbidden, "host access denied")
	case errors.Is(err, databaseservice.ErrInvalid):
		writeAPIError(writer, http.StatusBadRequest, "invalid database request")
	case errors.Is(err, databaseservice.ErrUnavailable):
		writeAPIError(writer, http.StatusServiceUnavailable, "database access unavailable")
	default:
		writeAPIError(writer, http.StatusBadGateway, "database operation unavailable")
	}
}
