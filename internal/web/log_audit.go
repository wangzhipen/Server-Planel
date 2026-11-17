package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/gin-gonic/gin"
)

// logAuditCapability is what an Agent registers when it ships host events
// (log audit LA1). Hosts whose Agent lacks it show "upgrade the Agent".
const logAuditCapability = "audit_logs"

// wireLogAudit builds the host event store (log audit design LA1). The chain
// key is the same one the operator audit uses.
func wireLogAudit(services *Services) {
	if services.LogAudit != nil || services.Database == nil {
		return
	}
	key := audit.ChainKey(os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY"))
	services.LogAudit = &logaudit.Service{Store: logaudit.NewSQLStore(services.Database, key)}
}

func (s *Server) startLogAudit() {
	if service := s.services.LogAudit; service != nil {
		go service.Run(context.Background())
	}
}

// agentLogs receives one batch of host events from an Agent.
func (s *Server) agentLogs(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.LogAudit == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "log audit unavailable")
		return
	}
	var payload protocol.LogsRequest
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid logs envelope")
		return
	}
	if _, record, ok := s.authenticatedAgentRecord(request, payload.Envelope); !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	} else if !hasAgentCapability(record.Identity.Capabilities, logAuditCapability) {
		writeAPIError(writer, http.StatusForbidden, "agent log capability is not registered")
		return
	}
	accepted, err := s.services.LogAudit.Ingest(request.Context(), payload.HostID, payload.Sources, payload.Events)
	if errors.Is(err, logaudit.ErrInvalid) {
		writeAPIError(writer, http.StatusBadRequest, "agent logs are invalid")
		return
	}
	if err != nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "log audit unavailable")
		return
	}
	_ = json.NewEncoder(writer).Encode(protocol.LogsResponse{Success: true, Accepted: accepted})
}

func (s *Server) logAuditHandler() *v8api.LogAuditHandler {
	return &v8api.LogAuditHandler{
		Service: s.services.LogAudit,
		Audit:   s.services.Audit,
		CanHost: s.dutyCanHost,
		VisibleHosts: func(user hosts.User) []string {
			if s.services.Hosts == nil {
				return nil
			}
			items, err := s.services.Hosts.AccessibleHosts(user)
			if err != nil {
				return nil
			}
			ids := make([]string, 0, len(items))
			for _, item := range items {
				ids = append(ids, item.ID)
			}
			return ids
		},
		Supported: func(c *gin.Context, hostID string) bool {
			if s.services.Agents == nil {
				return false
			}
			record, err := s.services.Agents.ByHost(c.Request.Context(), hostID)
			return err == nil && hasAgentCapability(record.Identity.Capabilities, logAuditCapability)
		},
	}
}
