package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func (s *Server) alertAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.Alerts == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "alert service unavailable")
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
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/alerts"), "/")
	if path == "rules" || strings.HasPrefix(path, "rules/") {
		s.alertRulesAPI(writer, request, user, strings.Trim(strings.TrimPrefix(path, "rules"), "/"))
		return
	}
	if path == "" {
		if request.Method != http.MethodGet {
			writeAPIError(writer, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		filter := alerts.Filter{HostID: request.URL.Query().Get("hostId"), State: request.URL.Query().Get("state"), Severity: request.URL.Query().Get("severity"), Limit: queryInt(request, "limit", 100), Offset: queryInt(request, "offset", 0)}
		items, total, err := s.services.Alerts.List(request.Context(), alertUser(user), filter)
		if err != nil {
			writeAlertError(writer, err)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "alerts": items, "total": total})
		return
	}
	parts := strings.Split(path, "/")
	if len(parts) != 1 || parts[0] == "" {
		writeAPIError(writer, http.StatusNotFound, "alert endpoint not found")
		return
	}
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	item, events, err := s.services.Alerts.Detail(request.Context(), alertUser(user), parts[0])
	if err != nil {
		writeAlertError(writer, err)
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "alert": item, "events": events})
}

func (s *Server) alertRulesAPI(writer http.ResponseWriter, request *http.Request, user auth.User, id string) {
	if id == "" {
		switch request.Method {
		case http.MethodGet:
			items, err := s.services.Alerts.ListRules(request.Context(), alertUser(user), request.URL.Query().Get("hostId"))
			if err != nil {
				writeAlertError(writer, err)
				return
			}
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "rules": items})
		case http.MethodPost:
			var input alerts.RuleInput
			if !decodeAgentRequest(writer, request, &input) {
				return
			}
			item, err := s.services.Alerts.CreateRule(request.Context(), alertUser(user), input)
			if err != nil {
				s.recordAudit(request.Context(), user, "alert.rule.create", input.HostID, input.Name, "failed", "alert rule creation failed")
				writeAlertError(writer, err)
				return
			}
			s.recordAudit(request.Context(), user, "alert.rule.create", item.HostID, item.ID, "success", "alert rule created")
			writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "rule": item})
		default:
			writeAPIError(writer, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}
	if strings.Contains(id, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid alert rule")
		return
	}
	switch request.Method {
	case http.MethodPatch:
		var input alerts.RuleInput
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		item, err := s.services.Alerts.UpdateRule(request.Context(), alertUser(user), id, input)
		if err != nil {
			s.recordAudit(request.Context(), user, "alert.rule.update", "", id, "failed", "alert rule update failed")
			writeAlertError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "alert.rule.update", item.HostID, id, "success", "alert rule updated")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "rule": item})
	case http.MethodDelete:
		if err := s.services.Alerts.DeleteRule(request.Context(), alertUser(user), id); err != nil {
			s.recordAudit(request.Context(), user, "alert.rule.delete", "", id, "failed", "alert rule deletion failed")
			writeAlertError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "alert.rule.delete", "", id, "success", "alert rule deleted")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
	default:
		writeAPIError(writer, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func alertUser(user auth.User) hosts.User { return hosts.User{ID: user.ID, Role: user.Role} }

func writeAlertError(writer http.ResponseWriter, err error) {
	status, message := http.StatusInternalServerError, "alert service unavailable"
	switch {
	case errors.Is(err, hosts.ErrDenied):
		status, message = http.StatusForbidden, "host access denied"
	case errors.Is(err, alerts.ErrNotFound):
		status, message = http.StatusNotFound, "alert object not found"
	case errors.Is(err, alerts.ErrInvalidRule):
		status, message = http.StatusBadRequest, "alert rule is invalid"
	case errors.Is(err, alerts.ErrUnavailable):
		status, message = http.StatusServiceUnavailable, "alert service unavailable"
	}
	writeAPIError(writer, status, message)
}
