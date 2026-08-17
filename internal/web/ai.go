package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func (s *Server) aiAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.AI == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "AI service unavailable")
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
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/ai"), "/")
	switch {
	case path == "providers":
		if request.Method != http.MethodGet {
			aiMethod(writer)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "providers": s.services.AI.Providers()})
	case path == "usage/summary":
		s.aiUsage(writer, request, user)
	case path == "conversations":
		s.aiConversations(writer, request, user)
	case strings.HasPrefix(path, "conversations/"):
		s.aiConversation(writer, request, user, strings.TrimPrefix(path, "conversations/"))
	case path == "chat":
		s.aiChat(writer, request, user)
	default:
		writeAPIError(writer, http.StatusNotFound, "AI endpoint not found")
	}
}

func (s *Server) aiConversations(writer http.ResponseWriter, request *http.Request, user auth.User) {
	uid := user.ID
	switch request.Method {
	case http.MethodGet:
		items, total, err := s.services.AI.ListConversations(request.Context(), uid, queryInt(request, "limit", 50), queryInt(request, "offset", 0))
		if err != nil {
			writeAIError(writer, err)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "conversations": items, "total": total})
	case http.MethodPost:
		var input struct {
			Title  string `json:"title"`
			HostID string `json:"hostId"`
		}
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		if input.HostID != "" {
			if s.services.Hosts == nil {
				writeAIError(writer, ai.ErrUnavailable)
				return
			}
			if _, err := s.services.Hosts.AuthorizeHost(toHostUser(user), input.HostID); err != nil {
				writeAIError(writer, hosts.ErrDenied)
				return
			}
		}
		item, err := s.services.AI.CreateConversation(request.Context(), uid, input.Title, input.HostID)
		if err != nil {
			writeAIError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "ai.conversation.create", "", item.ID, "success", "AI conversation created")
		writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "conversation": item})
	default:
		aiMethod(writer)
	}
}

func (s *Server) aiConversation(writer http.ResponseWriter, request *http.Request, user auth.User, id string) {
	parts := strings.Split(strings.Trim(id, "/"), "/")
	if len(parts) > 1 || parts[0] == "" {
		writeAPIError(writer, http.StatusBadRequest, "invalid conversation id")
		return
	}
	id = parts[0]
	switch request.Method {
	case http.MethodGet:
		item, err := s.services.AI.GetConversation(request.Context(), user.ID, id)
		if err != nil {
			writeAIError(writer, err)
			return
		}
		messages, err := s.services.AI.Messages(request.Context(), user.ID, id, queryInt(request, "limit", 100), queryInt(request, "offset", 0))
		if err != nil {
			writeAIError(writer, err)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "conversation": item, "messages": messages})
	case http.MethodPatch:
		var input struct {
			Title  string `json:"title"`
			HostID string `json:"hostId"`
		}
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		if input.HostID != "" {
			if s.services.Hosts == nil {
				writeAIError(writer, ai.ErrUnavailable)
				return
			}
			if _, err := s.services.Hosts.AuthorizeHost(toHostUser(user), input.HostID); err != nil {
				writeAIError(writer, hosts.ErrDenied)
				return
			}
		}
		item, err := s.services.AI.UpdateConversation(request.Context(), user.ID, id, input.Title, input.HostID)
		if err != nil {
			writeAIError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "ai.conversation.update", "", id, "success", "AI conversation updated")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "conversation": item})
	case http.MethodDelete:
		if err := s.services.AI.DeleteConversation(request.Context(), user.ID, id); err != nil {
			writeAIError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "ai.conversation.delete", "", id, "success", "AI conversation deleted")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
	default:
		aiMethod(writer)
	}
}

func (s *Server) aiUsage(writer http.ResponseWriter, request *http.Request, user auth.User) {
	if request.Method != http.MethodGet {
		aiMethod(writer)
		return
	}
	rangeValue := request.URL.Query().Get("range")
	hours := 24
	if rangeValue == "7d" {
		hours = 24 * 7
	}
	if rangeValue == "30d" {
		hours = 24 * 30
	}
	if rangeValue == "" {
		rangeValue = "24h"
	}
	summary, err := s.services.AI.UsageSummary(request.Context(), user.ID, time.Now().UTC().Add(-time.Duration(hours)*time.Hour))
	if err != nil {
		writeAIError(writer, err)
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "range": rangeValue, "summary": summary})
}

func (s *Server) aiChat(writer http.ResponseWriter, request *http.Request, user auth.User) {
	if request.Method != http.MethodPost {
		aiMethod(writer)
		return
	}
	var input ai.ChatRequest
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	input.UserID, input.UserRole = user.ID, user.Role
	if input.HostID != "" {
		if s.services.Hosts == nil {
			writeAIError(writer, ai.ErrUnavailable)
			return
		}
		if _, err := s.services.Hosts.AuthorizeHost(toHostUser(user), input.HostID); err != nil {
			writeAIError(writer, hosts.ErrDenied)
			return
		}
	}
	writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache, no-transform")
	writer.Header().Set("Connection", "keep-alive")
	writer.WriteHeader(http.StatusOK)
	if flusher, ok := writer.(http.Flusher); ok {
		flusher.Flush()
	}
	if err := s.services.AI.Stream(request.Context(), user.ID, input, writer); err != nil {
		_ = writeAIEvent(writer, map[string]string{"type": "error", "message": err.Error()})
	}
	if flusher, ok := writer.(http.Flusher); ok {
		flusher.Flush()
	}
}

func writeAIEvent(writer http.ResponseWriter, value any) error {
	return writeAIJSONEvent(writer, value)
}
func writeAIJSONEvent(writer http.ResponseWriter, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = writer.Write([]byte("data: " + string(encoded) + "\n\n"))
	return err
}
func aiMethod(writer http.ResponseWriter) {
	writeAPIError(writer, http.StatusMethodNotAllowed, "method not allowed")
}

func writeAIError(writer http.ResponseWriter, err error) {
	status, message := http.StatusInternalServerError, "AI service unavailable"
	switch {
	case errors.Is(err, hosts.ErrDenied):
		status, message = http.StatusForbidden, "host access denied"
	case errors.Is(err, ai.ErrNotFound):
		status, message = http.StatusNotFound, "AI conversation not found"
	case errors.Is(err, ai.ErrInvalid):
		status, message = http.StatusBadRequest, "AI request is invalid"
	case errors.Is(err, ai.ErrProviderUnavailable):
		status, message = http.StatusServiceUnavailable, "AI provider is unavailable"
	case errors.Is(err, ai.ErrUnavailable):
		status, message = http.StatusServiceUnavailable, "AI service unavailable"
	}
	writeAPIError(writer, status, message)
}
