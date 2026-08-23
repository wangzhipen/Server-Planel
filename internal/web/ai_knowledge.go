package web

import (
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/aiops"
)

func (s *Server) aiKnowledgeAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.AIKnowledge == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "AI knowledge base unavailable")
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
	switch request.Method {
	case http.MethodGet:
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "entries": s.services.AIKnowledge.List(queryInt(request, "limit", 50)), "readOnly": true})
	case http.MethodPost:
		if user.Role != "admin" {
			writeAPIError(writer, http.StatusForbidden, "admin access required")
			return
		}
		var input struct {
			Problem  string `json:"problem"`
			Solution string `json:"solution"`
			Analysis string `json:"analysis"`
		}
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		item, addErr := s.services.AIKnowledge.Add(input.Problem, input.Solution, input.Analysis)
		if addErr != nil {
			if addErr == aiops.ErrKnowledgeInvalid || strings.Contains(strings.ToLower(addErr.Error()), "sensitive") {
				writeAPIError(writer, http.StatusBadRequest, "sensitive or invalid knowledge content")
				return
			}
			writeAPIError(writer, http.StatusBadRequest, addErr.Error())
			return
		}
		s.recordAudit(request.Context(), user, "ai.knowledge.add", "", item.ID, "success", "AI knowledge entry added")
		writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "entry": item})
	default:
		writeAPIError(writer, http.StatusMethodNotAllowed, "AI knowledge method not allowed")
	}
}
