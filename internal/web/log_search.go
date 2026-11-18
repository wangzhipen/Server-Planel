package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
	"github.com/gin-gonic/gin"
)

// opsLogsCapability is what an Agent registers when it ships operational
// logs (log audit LA3).
const opsLogsCapability = "ops_logs"

// wireLogSearch builds the operational log store. Segments live next to the
// terminal recordings, under the panel's data directory.
func wireLogSearch(services *Services) {
	if services.OpLogs != nil || services.Database == nil || services.TermRec == nil || services.TermRec.Dir == "" {
		return
	}
	services.OpLogs = &oplog.Store{DB: services.Database, Dir: filepath.Join(filepath.Dir(services.TermRec.Dir), "logs")}
}

func (s *Server) startLogSearch() {
	if store := s.services.OpLogs; store != nil {
		go store.Run(context.Background())
	}
}

// agentOpsLogs receives one batch of operational log lines and answers with
// the sources the Agent should collect next.
func (s *Server) agentOpsLogs(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.OpLogs == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "operational logs unavailable")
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
	} else if !hasAgentCapability(record.Identity.Capabilities, opsLogsCapability) {
		writeAPIError(writer, http.StatusForbidden, "agent operational log capability is not registered")
		return
	}
	accepted, collect, err := s.services.OpLogs.Ingest(request.Context(), payload.HostID, payload.Sources, payload.Events)
	if errors.Is(err, oplog.ErrInvalid) {
		writeAPIError(writer, http.StatusBadRequest, "agent logs are invalid")
		return
	}
	if err != nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "operational logs unavailable")
		return
	}
	if collect == nil {
		collect = []protocol.OpsLogSource{}
	}
	_ = json.NewEncoder(writer).Encode(protocol.LogsResponse{Success: true, Accepted: accepted, Collect: collect})
}

func (s *Server) logSearchHandler(logAudit *v8api.LogAuditHandler) *v8api.LogSearchHandler {
	return &v8api.LogSearchHandler{
		Store:              s.services.OpLogs,
		Audit:              s.services.Audit,
		RetentionShortened: retentionShortened(&s.services),
		CanHost:            logAudit.CanHost,
		VisibleHosts:       logAudit.VisibleHosts,
		Host: func(c *gin.Context, hostID string) (string, bool, bool) {
			platform, found := "linux", s.services.Hosts == nil
			if s.services.Hosts != nil {
				if host, err := s.services.Hosts.AuthorizeHost(hosts.User{Role: "admin"}, hostID); err == nil {
					found = true
					if strings.Contains(strings.ToLower(host.OS), "windows") {
						platform = "windows"
					}
				}
			}
			if s.services.Agents == nil {
				return platform, false, found
			}
			record, err := s.services.Agents.ByHost(c.Request.Context(), hostID)
			if err != nil {
				return platform, false, found
			}
			if os := strings.ToLower(record.Identity.OS); os != "" {
				platform = "linux"
				if strings.Contains(os, "windows") {
					platform = "windows"
				}
			}
			return platform, hasAgentCapability(record.Identity.Capabilities, opsLogsCapability), found
		},
	}
}
