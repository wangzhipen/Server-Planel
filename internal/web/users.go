package web

import (
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

// usersAPI serves admin-only user management plus self password change. Every
// request is authenticated first; authorization is enforced server-side, never
// by hiding UI buttons.
func (s *Server) usersAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "user management unavailable")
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

	path := ""
	switch {
	case strings.HasPrefix(request.URL.Path, "/api/v4/users"):
		path = strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/users"), "/")
	case strings.HasPrefix(request.URL.Path, "/api/users"):
		path = strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/users"), "/")
	}

	// Self password change is available to any authenticated user.
	if path == "me/password" && request.Method == http.MethodPut {
		s.selfPassword(writer, request, user)
		return
	}

	// Everything else is admin-only.
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}

	switch {
	case path == "":
		switch request.Method {
		case http.MethodGet:
			items, err := s.services.Auth.ListUsers(request.Context())
			if err != nil {
				writeUserError(writer, err)
				return
			}
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "users": items})
		case http.MethodPost:
			s.createUser(writer, request, user)
		default:
			writeAPIError(writer, http.StatusMethodNotAllowed, "method not allowed")
		}
	case strings.HasSuffix(path, "/password") && request.Method == http.MethodPut:
		id := strings.TrimSuffix(path, "/password")
		var input struct {
			Password string `json:"password"`
		}
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		if err := s.services.Auth.SetPassword(request.Context(), id, input.Password); err != nil {
			writeUserError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "user.password.change", "", id, "success", "user password reset by admin")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
	case strings.HasSuffix(path, "/hosts"):
		id := strings.TrimSuffix(path, "/hosts")
		s.userHosts(writer, request, user, id, "")
	case strings.Contains(path, "/hosts/"):
		parts := strings.SplitN(path, "/hosts/", 2)
		s.userHosts(writer, request, user, parts[0], parts[1])
	default:
		switch request.Method {
		case http.MethodPut:
			var input struct {
				Role   string `json:"role"`
				Status string `json:"status"`
			}
			if !decodeAgentRequest(writer, request, &input) {
				return
			}
			item, err := s.services.Auth.UpdateUser(request.Context(), path, input.Role, input.Status)
			if err != nil {
				writeUserError(writer, err)
				return
			}
			s.recordAudit(request.Context(), user, "user.update", "", path, "success", "user role/status updated")
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "user": item})
		case http.MethodDelete:
			if err := s.services.Auth.SoftDeleteUser(request.Context(), path); err != nil {
				writeUserError(writer, err)
				return
			}
			s.recordAudit(request.Context(), user, "user.delete", "", path, "success", "user soft deleted")
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
		default:
			writeAPIError(writer, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

func (s *Server) createUser(writer http.ResponseWriter, request *http.Request, actor auth.User) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	users, listErr := s.services.Auth.ListUsers(request.Context())
	if listErr != nil {
		writeUserError(writer, listErr)
		return
	}
	agents := 0
	if s.services.Database != nil {
		_ = s.services.Database.QueryRowContext(request.Context(), "SELECT COUNT(*) FROM agents").Scan(&agents)
	}
	if err := s.validateLicenseCapacity(request.Context(), agents, len(users)+1); err != nil {
		writeAPIError(writer, http.StatusForbidden, "license user limit exceeded")
		return
	}
	item, err := s.services.Auth.CreateUser(request.Context(), input.Username, input.Password, input.Role)
	if err != nil {
		writeUserError(writer, err)
		return
	}
	s.recordAudit(request.Context(), actor, "user.create", "", item.ID, "success", "user created")
	writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "user": item})
}

func (s *Server) selfPassword(writer http.ResponseWriter, request *http.Request, user auth.User) {
	var input struct {
		Current string `json:"currentPassword"`
		Next    string `json:"password"`
	}
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	if err := s.services.Auth.CheckPassword(request.Context(), user.Username, input.Current); err != nil {
		writeAPIError(writer, http.StatusForbidden, "current password is incorrect")
		return
	}
	if err := s.services.Auth.SetPassword(request.Context(), user.ID, input.Next); err != nil {
		writeUserError(writer, err)
		return
	}
	s.recordAudit(request.Context(), user, "user.password.change", "", user.ID, "success", "user changed own password")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) userHosts(writer http.ResponseWriter, request *http.Request, actor auth.User, userID, hostID string) {
	switch request.Method {
	case http.MethodGet:
		ids, err := s.services.Auth.ListUserHosts(request.Context(), userID)
		if err != nil {
			writeUserError(writer, err)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hostIds": ids})
	case http.MethodPost:
		var input struct {
			HostID string `json:"hostId"`
		}
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		if input.HostID == "" {
			input.HostID = hostID
		}
		if err := s.services.Auth.GrantHost(request.Context(), userID, input.HostID); err != nil {
			writeUserError(writer, err)
			return
		}
		s.recordAudit(request.Context(), actor, "user.host.grant", input.HostID, userID, "success", "host granted")
		s.PublishRuntimeEvent("permissions.changed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
	case http.MethodDelete:
		if hostID == "" {
			writeAPIError(writer, http.StatusBadRequest, "hostId required")
			return
		}
		if err := s.services.Auth.RevokeHost(request.Context(), userID, hostID); err != nil {
			writeUserError(writer, err)
			return
		}
		s.recordAudit(request.Context(), actor, "user.host.remove", hostID, userID, "success", "host revoked")
		s.PublishRuntimeEvent("permissions.changed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
	default:
		writeAPIError(writer, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func writeUserError(writer http.ResponseWriter, err error) {
	status, message := http.StatusInternalServerError, "user management failed"
	switch {
	case err == auth.ErrLastAdmin:
		status, message = http.StatusConflict, "cannot remove the last active admin"
	case err == auth.ErrUserNotFound:
		status, message = http.StatusNotFound, "user not found"
	case err == auth.ErrUserExists:
		status, message = http.StatusConflict, "user already exists"
	case err == auth.ErrUnavailable:
		status, message = http.StatusServiceUnavailable, "user management unavailable"
	}
	writeAPIError(writer, status, message)
}
