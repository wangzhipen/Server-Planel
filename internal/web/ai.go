package web

import (
	"bufio"
	"bytes"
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
		if request.Method == http.MethodGet {
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "providers": s.services.AI.Providers(), "managed": s.aiManagedProviders(request)})
			return
		}
		if request.Method == http.MethodPost {
			s.aiProviderSave(writer, request, user, "")
			return
		}
		aiMethod(writer)
	case strings.HasPrefix(path, "providers/"):
		rest := strings.Trim(strings.TrimPrefix(path, "providers/"), "/")
		if rest == "" {
			writeAPIError(writer, http.StatusBadRequest, "provider id required")
			return
		}
		if strings.HasSuffix(rest, "/capability-override") {
			s.aiProviderCapabilityOverride(writer, request, user, strings.TrimSuffix(rest, "/capability-override"))
			return
		}
		if strings.HasSuffix(rest, "/test") {
			s.aiProviderTest(writer, request, user, strings.TrimSuffix(rest, "/test"))
			return
		}
		switch request.Method {
		case http.MethodPatch:
			s.aiProviderSave(writer, request, user, rest)
		case http.MethodDelete:
			s.aiProviderDelete(writer, request, user, rest)
		default:
			aiMethod(writer)
		}
	case path == "suggest":
		if request.Method != http.MethodGet {
			aiMethod(writer)
			return
		}
		s.aiSuggest(writer, request, user)
	case path == "ops-analysis":
		s.aiOpsAnalysis(writer, request, user)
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

func (s *Server) aiProviderCapabilityOverride(writer http.ResponseWriter, request *http.Request, user auth.User, providerID string) {
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		writeAPIError(writer, http.StatusBadRequest, "provider id required")
		return
	}
	model := strings.TrimSpace(request.URL.Query().Get("model"))
	if request.Method == http.MethodPost {
		var input struct {
			Model                 string `json:"model"`
			SupportsToolsOverride bool   `json:"supportsToolsOverride"`
			Reason                string `json:"reason"`
			ExpiresInHours        int    `json:"expiresInHours"`
		}
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		model = strings.TrimSpace(input.Model)
		if input.ExpiresInHours == 0 {
			input.ExpiresInHours = 24
		}
		override, err := s.services.AI.CreateProviderCapabilityOverride(request.Context(), providerID, model, input.SupportsToolsOverride, input.Reason, user.Username, time.Duration(input.ExpiresInHours)*time.Hour)
		if err != nil {
			writeAIError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "ai.provider.capability_override.create", "", providerID+"/"+model, "success", "provider capability override created")
		s.PublishRuntimeEvent("contract.changed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "override": override})
		return
	}
	if model == "" {
		writeAPIError(writer, http.StatusBadRequest, "model required")
		return
	}
	switch request.Method {
	case http.MethodGet:
		override, ok := s.services.AI.ProviderCapabilityOverride(request.Context(), providerID, model)
		if !ok {
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "override": nil})
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "override": override})
	case http.MethodDelete:
		if err := s.services.AI.DeleteProviderCapabilityOverride(request.Context(), providerID, model); err != nil {
			writeAIError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "ai.provider.capability_override.delete", "", providerID+"/"+model, "success", "provider capability override deleted")
		s.PublishRuntimeEvent("contract.changed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
	default:
		aiMethod(writer)
	}
}

func (s *Server) aiManagedProviders(request *http.Request) []ai.ProviderPublic {
	if s.services.AI == nil {
		return []ai.ProviderPublic{}
	}
	store := s.aiProviderStore()
	if store == nil {
		return []ai.ProviderPublic{}
	}
	return store.List(request.Context())
}

// aiProviderStore reaches the registry attached to the AI service. It returns nil
// when the service has no store (e.g. secret box misconfigured), failing closed.
func (s *Server) aiProviderStore() *ai.ProviderStore {
	if s.services.AI == nil {
		return nil
	}
	return s.services.AI.ProviderStore()
}

func (s *Server) aiProviderSave(writer http.ResponseWriter, request *http.Request, user auth.User, id string) {
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	store := s.aiProviderStore()
	if store == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "AI provider store unavailable")
		return
	}
	var input ai.ProviderInput
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	item, err := store.Save(request.Context(), id, input)
	if err != nil {
		writeAIError(writer, err)
		return
	}
	s.recordAudit(request.Context(), user, "ai.provider.save", "", item.ID, "success", "AI provider saved")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "provider": item})
}

func (s *Server) aiProviderDelete(writer http.ResponseWriter, request *http.Request, user auth.User, id string) {
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	store := s.aiProviderStore()
	if store == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "AI provider store unavailable")
		return
	}
	if err := store.Delete(request.Context(), id); err != nil {
		writeAIError(writer, err)
		return
	}
	s.recordAudit(request.Context(), user, "ai.provider.delete", "", id, "success", "AI provider deleted")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) aiProviderTest(writer http.ResponseWriter, request *http.Request, user auth.User, id string) {
	if request.Method != http.MethodPost {
		aiMethod(writer)
		return
	}
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	var input struct {
		Model string `json:"model"`
	}
	if request.Body != nil && request.ContentLength != 0 && !decodeAgentRequest(writer, request, &input) {
		return
	}
	report, err := s.services.AI.TestProviderCapabilities(request.Context(), id, input.Model)
	if err != nil {
		writeAIError(writer, err)
		return
	}
	s.recordAudit(request.Context(), user, "ai.provider.test", "", id, "success", "AI provider capability probe completed")
	s.PublishRuntimeEvent("contract.changed")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "status": "ok", "capabilities": report})
}

// aiSuggest returns curated, read-only diagnostic command suggestions for the
// selected host OS. Mutating actions are flagged high-risk and are never
// executed automatically; the UI must require explicit user confirmation.
func (s *Server) aiSuggest(writer http.ResponseWriter, request *http.Request, user auth.User) {
	hostID := request.URL.Query().Get("hostId")
	topic := strings.ToLower(strings.TrimSpace(request.URL.Query().Get("topic")))
	if hostID == "" {
		writeAPIError(writer, http.StatusBadRequest, "hostId required")
		return
	}
	if s.services.Hosts == nil {
		writeAIError(writer, ai.ErrUnavailable)
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(toHostUser(user), hostID)
	if err != nil {
		writeAIError(writer, hosts.ErrDenied)
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "os": host.OS, "suggestions": aiCommandSuggestions(host.OS, topic)})
}

// aiOpsAnalysis is deliberately a read-only wrapper around the existing AI
// stream. The prompt and context contract prohibit command execution; this
// endpoint only returns an analysis report for an authorized Host.
func (s *Server) aiOpsAnalysis(writer http.ResponseWriter, request *http.Request, user auth.User) {
	if request.Method != http.MethodPost {
		aiMethod(writer)
		return
	}
	var input struct {
		HostID     string `json:"hostId"`
		ProviderID string `json:"providerId"`
		Model      string `json:"model"`
	}
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	if strings.TrimSpace(input.HostID) == "" || s.services.Hosts == nil {
		writeAPIError(writer, http.StatusBadRequest, "hostId required")
		return
	}
	if _, err := s.services.Hosts.AuthorizeHost(toHostUser(user), input.HostID); err != nil {
		writeAIError(writer, hosts.ErrDenied)
		return
	}
	prompt := "只读分析当前主机的 Host Context、Monitoring、Logs、Alerts 和 Docker 状态（包含容器状态与日志摘要）。输出健康结论、可能根因、风险等级和建议的验证步骤；禁止执行命令、修改配置或提供自动执行动作。"
	var output bytes.Buffer
	err := s.services.AI.Stream(request.Context(), user.ID, ai.ChatRequest{ProviderID: input.ProviderID, Model: input.Model, HostID: input.HostID, ContextType: "ops-analysis", UserID: user.ID, UserRole: user.Role, Messages: []ai.ChatMessage{{Role: "user", Content: prompt}}}, &output)
	if err != nil {
		writeAIError(writer, err)
		return
	}
	report := strings.Builder{}
	scanner := bufio.NewScanner(strings.NewReader(output.String()))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var event struct{ Type, Content, Reasoning string }
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event) == nil && event.Type == "delta" {
			report.WriteString(event.Content)
		}
	}
	s.recordAudit(request.Context(), user, "ai.ops-analysis", input.HostID, "", "success", "read-only AI operations analysis")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hostId": input.HostID, "readOnly": true, "report": report.String()})
}

type commandSuggestion struct {
	Command     string `json:"command"`
	Description string `json:"description"`
	Risk        string `json:"risk"`
}

func aiCommandSuggestions(osName, topic string) []commandSuggestion {
	windows := strings.Contains(strings.ToLower(osName), "windows")
	all := map[string][]commandSuggestion{}
	if windows {
		all = map[string][]commandSuggestion{
			"cpu":     {{Command: "Get-Process | Sort-Object CPU -Descending | Select-Object -First 10 Name,CPU", Description: "列出 CPU 占用最高的进程", Risk: "low"}, {Command: "Get-Counter '\\Processor(_Total)\\% Processor Time'", Description: "采样总 CPU 使用率", Risk: "low"}},
			"disk":    {{Command: "Get-PSDrive -PSProvider FileSystem | Select-Object Name,Used,Free", Description: "查看各磁盘使用与剩余", Risk: "low"}},
			"network": {{Command: "Get-NetAdapter | Select-Object Name,Status,LinkSpeed", Description: "查看网卡状态与速率", Risk: "low"}, {Command: "Test-Connection 127.0.0.1 -Count 2", Description: "本地连通性自检", Risk: "low"}},
			"service": {{Command: "Get-Service | Where-Object Status -ne 'Running'", Description: "列出未运行的服务", Risk: "low"}},
		}
	} else {
		all = map[string][]commandSuggestion{
			"cpu":     {{Command: "top -b -n 1 | head -n 15", Description: "查看 CPU 占用最高的进程", Risk: "low"}, {Command: "uptime", Description: "查看负载均值", Risk: "low"}},
			"disk":    {{Command: "df -h", Description: "查看磁盘使用率", Risk: "low"}, {Command: "iostat -x 1 1", Description: "查看磁盘 IO", Risk: "low"}},
			"network": {{Command: "ss -s", Description: "查看套接字统计", Risk: "low"}, {Command: "ip -s link", Description: "查看网卡流量", Risk: "low"}},
			"service": {{Command: "systemctl --failed", Description: "列出失败的服务", Risk: "low"}},
		}
	}
	if topic != "" {
		if list, ok := all[topic]; ok {
			return list
		}
	}
	// default: return a safe overview set
	merged := []commandSuggestion{}
	for _, key := range []string{"cpu", "disk", "network", "service"} {
		merged = append(merged, all[key]...)
	}
	return merged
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
