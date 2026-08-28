package web

import (
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// hostBackupAPI exposes the existing database backup store as a host-bound
// backup capability. It never returns the filesystem path and every lookup is
// constrained by hostID before a status, download, restore, or delete action.
func (s *Server) hostBackupAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.DatabaseBackups == nil || s.services.Auth == nil || s.services.Hosts == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host backup capability unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/hosts/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] != "backups" || len(parts) > 4 {
		writeAPIError(writer, http.StatusBadRequest, "invalid host backup path")
		return
	}
	hostID := parts[0]
	if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID); err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	if len(parts) == 2 {
		s.hostBackupCollection(writer, request, user, hostID)
		return
	}
	backupID := parts[2]
	backup, err := s.services.DatabaseBackups.Get(request.Context(), backupID)
	if err != nil || backup.HostID != hostID {
		writeAPIError(writer, http.StatusNotFound, "host backup not found")
		return
	}
	if len(parts) == 4 && parts[3] == "status" && request.Method == http.MethodGet {
		s.recordAudit(request.Context(), user, "database.backup.status", hostID, backup.Database, "success", "host backup status viewed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "backup": publicHostBackup(backup), "status": "complete", "canRestore": true})
		return
	}
	if len(parts) == 4 && parts[3] == "download" && request.Method == http.MethodGet {
		s.recordAudit(request.Context(), user, "database.backup.download", hostID, backup.Database, "success", "host backup download requested")
		writer.Header().Set("Content-Type", "application/sql")
		writer.Header().Set("Content-Disposition", `attachment; filename="`+backup.ID+`.sql"`)
		http.ServeFile(writer, request, backup.Path)
		return
	}
	if len(parts) == 4 && parts[3] == "restore" && request.Method == http.MethodPost {
		if user.Role != "admin" {
			writeAPIError(writer, http.StatusForbidden, "admin access required")
			return
		}
		var input databaseInput
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		input.Action, input.BackupID, input.Database = "restore", backup.ID, backup.Database
		if input.RestoreDatabase == "" {
			input.RestoreDatabase = backup.Database
		}
		s.databaseMutate(writer, request, user, hostID, input)
		return
	}
	if len(parts) == 3 && request.Method == http.MethodDelete {
		if user.Role != "admin" {
			writeAPIError(writer, http.StatusForbidden, "admin access required")
			return
		}
		if err := s.services.DatabaseBackups.Delete(request.Context(), backup.ID); err != nil {
			writeAPIError(writer, http.StatusNotFound, "host backup not found")
			return
		}
		s.recordAudit(request.Context(), user, "database.backup.delete", hostID, backup.Database, "success", "host backup record deleted")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
		return
	}
	writeAPIError(writer, http.StatusMethodNotAllowed, "host backup method not allowed")
}

func (s *Server) hostBackupCollection(writer http.ResponseWriter, request *http.Request, user auth.User, hostID string) {
	if request.Method == http.MethodGet {
		items, err := s.services.DatabaseBackups.ListByHost(request.Context(), hostID)
		if err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "host backups unavailable")
			return
		}
		backups := make([]map[string]any, 0, len(items))
		for _, item := range items {
			backups = append(backups, publicHostBackup(item))
		}
		s.recordAudit(request.Context(), user, "database.backup.list", hostID, "", "success", "host backups listed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "backups": backups})
		return
	}
	if request.Method == http.MethodPost {
		if user.Role != "admin" {
			writeAPIError(writer, http.StatusForbidden, "admin access required")
			return
		}
		var input databaseInput
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		input.Action = "backup"
		s.databaseMutate(writer, request, user, hostID, input)
		return
	}
	writeAPIError(writer, http.StatusMethodNotAllowed, "host backup method not allowed")
}

func publicHostBackup(item databaseservice.Backup) map[string]any {
	return map[string]any{"id": item.ID, "hostId": item.HostID, "engine": item.Engine, "database": item.Database, "sha256": item.SHA256, "createdAt": item.CreatedAt, "status": "complete", "canRestore": true}
}
