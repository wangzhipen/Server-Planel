package web

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

func (s *Server) settingsAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.Settings == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "settings unavailable")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	if request.URL.Path != "/api/v4/settings/panel" {
		writeAPIError(writer, http.StatusNotFound, "settings endpoint not found")
		return
	}
	switch request.Method {
	case http.MethodGet:
		value, err := s.services.Settings.Panel(request.Context())
		if err != nil {
			writeSettingsError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "settings.read", "", "panel", "success", "settings read")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "settings": value})
	case http.MethodPut:
		var value settings.Panel
		if !decodeAgentRequest(writer, request, &value) {
			return
		}
		saved, err := s.services.Settings.SavePanel(request.Context(), value)
		if err != nil {
			s.recordAudit(request.Context(), user, "settings.update", "", "panel", "failed", "settings update failed")
			writeSettingsError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "settings.update", "", "panel", "success", "settings updated")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "settings": saved})
	default:
		writeAPIError(writer, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func writeSettingsError(writer http.ResponseWriter, err error) {
	status, message := http.StatusInternalServerError, "settings unavailable"
	switch {
	case errors.Is(err, hosts.ErrDenied):
		status, message = http.StatusForbidden, "access denied"
	case errors.Is(err, settings.ErrInvalid):
		status, message = http.StatusBadRequest, "settings are invalid"
	case errors.Is(err, settings.ErrUnavailable):
		status, message = http.StatusServiceUnavailable, "settings unavailable"
	}
	writeAPIError(writer, status, message)
}
