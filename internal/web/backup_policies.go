package web

import (
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/backup"
)

func (s *Server) backupPoliciesAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.BackupPolicies == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "backup policy service unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	if request.Method == http.MethodGet {
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "policies": s.services.BackupPolicies.List(request.Context())})
		return
	}
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	switch request.Method {
	case http.MethodPost, http.MethodPatch:
		var item backup.Policy
		if !decodeAgentRequest(writer, request, &item) {
			return
		}
		saved, err := s.services.BackupPolicies.Save(request.Context(), item)
		if err != nil {
			writeAPIError(writer, http.StatusBadRequest, err.Error())
			return
		}
		s.recordAudit(request.Context(), user, "backup.policy.save", "", saved.ID, "success", "backup policy saved")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "policy": saved})
	case http.MethodDelete:
		id := strings.TrimSpace(request.URL.Query().Get("id"))
		if id == "" {
			writeAPIError(writer, http.StatusBadRequest, "policy id required")
			return
		}
		if err := s.services.BackupPolicies.Delete(request.Context(), id); err != nil {
			writeAPIError(writer, http.StatusBadRequest, err.Error())
			return
		}
		s.recordAudit(request.Context(), user, "backup.policy.delete", "", id, "success", "backup policy deleted")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
	default:
		writeAPIError(writer, http.StatusMethodNotAllowed, "backup policy method not allowed")
	}
}
