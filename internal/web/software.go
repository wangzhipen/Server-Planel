package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/software"
)

// softwareAPI is the sole HTTP adapter for the allowlisted deployment service.
// It intentionally accepts only catalog identifiers and never a command or
// installer URL supplied by the browser.
func (s *Server) softwareAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.Software == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "software unavailable")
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
	path := strings.TrimPrefix(request.URL.Path, "/api/v4/software")
	path = strings.Trim(path, "/")
	switch path {
	case "installed":
		if request.Method != http.MethodGet {
			softwareMethod(writer)
			return
		}
		hostID := strings.TrimSpace(request.URL.Query().Get("hostId"))
		items, inventoryErr := s.services.Software.Installed(request.Context(), toHostUser(user), hostID)
		if inventoryErr != nil {
			s.recordAudit(request.Context(), user, "software.inventory", hostID, "", "failed", "software inventory failed")
			writeSoftwareError(writer, inventoryErr)
			return
		}
		s.recordAudit(request.Context(), user, "software.inventory", hostID, "", "success", "software inventory completed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "installed": items})
		return
	case "bundles/deploy":
		if request.Method != http.MethodPost {
			softwareMethod(writer)
			return
		}
		var payload struct {
			HostID            string            `json:"hostId"`
			BundleID          string            `json:"bundleId"`
			Version           string            `json:"version"`
			ComponentVersions map[string]string `json:"componentVersions"`
			TargetDir         string            `json:"targetDir"`
		}
		if !decodeAgentRequest(writer, request, &payload) {
			return
		}
		deployment, deployErr := s.services.Software.DeployBundle(request.Context(), toHostUser(user), payload.HostID, payload.BundleID, payload.Version, payload.ComponentVersions, payload.TargetDir)
		if deployErr != nil {
			s.recordAudit(request.Context(), user, "software.bundle.deploy", payload.HostID, payload.BundleID, "failed", "software bundle deployment failed")
			writeSoftwareError(writer, deployErr)
			return
		}
		s.recordAudit(request.Context(), user, "software.bundle.deploy", payload.HostID, payload.BundleID, "success", "software bundle deployment created")
		writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "deployment": deployment})
		return
	case "preflight":
		if request.Method != http.MethodPost {
			softwareMethod(writer)
			return
		}
		var payload struct {
			HostID    string `json:"hostId"`
			Software  string `json:"softwareId"`
			Version   string `json:"version"`
			TargetDir string `json:"targetDir"`
		}
		if !decodeAgentRequest(writer, request, &payload) {
			return
		}
		preflight, preflightErr := s.services.Software.Preflight(request.Context(), toHostUser(user), payload.HostID, payload.TargetDir, payload.Software, payload.Version)
		if preflightErr != nil {
			writeSoftwareError(writer, preflightErr)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "preflight": preflight})
		return
	case "catalog":
		if request.Method != http.MethodGet {
			softwareMethod(writer)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "software": s.services.Software.Catalog()})
		return
	case "bundles":
		if request.Method != http.MethodGet {
			softwareMethod(writer)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "bundles": s.services.Software.Bundles()})
		return
	case "bundles/plan":
		if request.Method != http.MethodPost {
			softwareMethod(writer)
			return
		}
		var payload struct {
			BundleID          string            `json:"bundleId"`
			Version           string            `json:"version"`
			ComponentVersions map[string]string `json:"componentVersions"`
			TargetDir         string            `json:"targetDir"`
		}
		if !decodeAgentRequest(writer, request, &payload) {
			return
		}
		plan, planErr := s.services.Software.Plan(payload.BundleID, payload.Version, payload.ComponentVersions, payload.TargetDir)
		if planErr != nil {
			writeSoftwareError(writer, planErr)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "plan": plan})
		return
	}
	if path == "tasks" {
		s.softwareTasksCollection(writer, request, user)
		return
	}
	if !strings.HasPrefix(path, "tasks/") {
		writeAPIError(writer, http.StatusNotFound, "software endpoint not found")
		return
	}
	parts := strings.Split(strings.TrimPrefix(path, "tasks/"), "/")
	if len(parts) == 0 || parts[0] == "" || len(parts) > 2 || (len(parts) == 2 && parts[1] == "") {
		writeAPIError(writer, http.StatusBadRequest, "invalid software task path")
		return
	}
	taskID := parts[0]
	if len(parts) == 1 {
		if request.Method != http.MethodGet {
			softwareMethod(writer)
			return
		}
		task, getErr := s.services.Software.Get(request.Context(), toHostUser(user), taskID)
		if getErr != nil {
			writeSoftwareError(writer, getErr)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "task": task})
		return
	}
	switch parts[1] {
	case "logs":
		s.softwareTaskLogs(writer, request, user, taskID)
	case "events":
		s.softwareTaskEvents(writer, request, user, taskID)
	case "start", "cancel":
		if request.Method != http.MethodPost {
			softwareMethod(writer)
			return
		}
		var task software.Task
		var actionErr error
		if parts[1] == "start" {
			actionErr = s.services.Software.Start(request.Context(), toHostUser(user), taskID)
		} else {
			var running bool
			task, running, actionErr = s.services.Software.Cancel(request.Context(), toHostUser(user), taskID)
			_ = running
		}
		if actionErr != nil {
			s.recordAudit(request.Context(), user, "software."+parts[1], taskID, "", "failed", "software task action failed")
			writeSoftwareError(writer, actionErr)
			return
		}
		if task.ID == "" {
			task, actionErr = s.services.Software.Get(request.Context(), toHostUser(user), taskID)
			if actionErr != nil {
				writeSoftwareError(writer, actionErr)
				return
			}
		}
		s.recordAudit(request.Context(), user, "software."+parts[1], task.HostID, task.ID, "success", "software task action completed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "task": task})
	default:
		writeAPIError(writer, http.StatusNotFound, "software task endpoint not found")
	}
}

func (s *Server) softwareTasksCollection(writer http.ResponseWriter, request *http.Request, user auth.User) {
	switch request.Method {
	case http.MethodGet:
		filter := software.Filter{HostID: strings.TrimSpace(request.URL.Query().Get("hostId")), Status: software.Status(strings.TrimSpace(request.URL.Query().Get("status")))}
		filter.Limit, filter.Offset = queryInt(request, "limit", 50), queryInt(request, "offset", 0)
		items, total, err := s.services.Software.List(request.Context(), toHostUser(user), filter)
		if err != nil {
			writeSoftwareError(writer, err)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "tasks": items, "total": total})
	case http.MethodPost:
		var payload struct {
			HostID    string `json:"hostId"`
			Operation string `json:"operation"`
			Software  string `json:"softwareId"`
			Version   string `json:"version"`
			TargetDir string `json:"targetDir"`
		}
		if !decodeAgentRequest(writer, request, &payload) {
			return
		}
		task, err := s.services.Software.Create(request.Context(), toHostUser(user), payload.HostID, payload.Operation, payload.Software, payload.Version, payload.TargetDir)
		if err != nil {
			s.recordAudit(request.Context(), user, "software.create", payload.HostID, payload.Software, "failed", "software task creation failed")
			writeSoftwareError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "software.create", task.HostID, task.Software, "success", "software task created")
		writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "task": task})
	default:
		softwareMethod(writer)
	}
}

func (s *Server) softwareTaskLogs(writer http.ResponseWriter, request *http.Request, user auth.User, id string) {
	if request.Method != http.MethodGet {
		softwareMethod(writer)
		return
	}
	task, err := s.services.Software.Get(request.Context(), toHostUser(user), id)
	if err != nil {
		writeSoftwareError(writer, err)
		return
	}
	store := s.services.Software.Store
	logs, err := store.Logs(request.Context(), task.ID, queryInt(request, "after", 0), queryInt(request, "limit", 200))
	if err != nil {
		writeSoftwareError(writer, err)
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "task": task, "logs": logs})
}

func (s *Server) softwareTaskEvents(writer http.ResponseWriter, request *http.Request, user auth.User, id string) {
	if request.Method != http.MethodGet {
		softwareMethod(writer)
		return
	}
	task, err := s.services.Software.Get(request.Context(), toHostUser(user), id)
	if err != nil {
		writeSoftwareError(writer, err)
		return
	}
	events, err := s.services.Software.Store.Events(request.Context(), task.ID)
	if err != nil {
		writeSoftwareError(writer, err)
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "task": task, "events": events})
}

func toHostUser(user auth.User) hosts.User { return hosts.User{ID: user.ID, Role: user.Role} }

func queryInt(request *http.Request, key string, fallback int) int {
	value, err := strconv.Atoi(request.URL.Query().Get(key))
	if err != nil {
		return fallback
	}
	return value
}

func softwareMethod(writer http.ResponseWriter) {
	writeAPIError(writer, http.StatusMethodNotAllowed, "method not allowed")
}

func writeSoftwareError(writer http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	message := "software service unavailable"
	switch {
	case errors.Is(err, hosts.ErrDenied):
		status, message = http.StatusForbidden, "host access denied"
	case errors.Is(err, software.ErrTaskNotFound):
		status, message = http.StatusNotFound, "software task not found"
	case errors.Is(err, software.ErrUnsupportedSoftware), errors.Is(err, software.ErrInvalidVersion), errors.Is(err, software.ErrInvalidTargetDir), errors.Is(err, software.ErrUnsupportedTarget), errors.Is(err, software.ErrInvalidTask):
		status, message = http.StatusBadRequest, "software request is invalid"
	case errors.Is(err, software.ErrInvalidTransition):
		status, message = http.StatusConflict, "software task state does not allow this operation"
	case errors.Is(err, software.ErrUnavailable):
		status, message = http.StatusServiceUnavailable, "software deployment unavailable"
	case errors.Is(err, context.Canceled):
		status, message = http.StatusRequestTimeout, "software request cancelled"
	}
	writeAPIError(writer, status, message)
}
