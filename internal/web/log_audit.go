package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/termrec"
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
	store := logaudit.NewSQLStore(services.Database, key)
	// Records older than 30 days move to compressed segments (batch 2).
	store.ArchiveDir = filepath.Join(cmp.Or(os.Getenv("PANEL_DATA_DIR"), "data"), "log-audit-archive")
	service := &logaudit.Service{Store: store}
	// LA2: the Agent signs its command ledger with its credential's digest,
	// which is what the panel stores.
	if agents := services.Agents; agents != nil {
		service.LedgerKey = func(ctx context.Context, hostID string) []byte {
			digest, err := agents.CredentialDigest(ctx, hostID)
			if err != nil || len(digest) != 32 {
				return nil
			}
			return digest
		}
	}
	if recordings := services.TermRec; recordings != nil {
		service.Sessions = func(_ context.Context, hostID string, from, to time.Time) []logaudit.TerminalSession {
			return terminalSessions(recordings.List(hostID, 500), from, to)
		}
	}
	services.LogAudit = service
	// Every changing command sent to an Agent goes into the panel's half of
	// the command ledger.
	agenttunnel.SetCommandRecorder(func(d agenttunnel.Dispatch) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := service.RecordDispatch(ctx, logaudit.Dispatch{CommandID: d.CommandID, HostID: d.HostID, AgentID: d.AgentID, UserID: d.UserID, TraceID: d.TraceID, SessionID: d.SessionID, Purpose: d.Purpose, Summary: d.Summary, SentAt: d.SentAt, Routine: d.Routine}); err != nil {
			log.Printf("command ledger: record %s on %s: %v", d.CommandID, d.HostID, err)
		}
	})
}

// terminalSessions turns recordings into the sessions overlapping a range.
func terminalSessions(list []termrec.Meta, from, to time.Time) []logaudit.TerminalSession {
	out := []logaudit.TerminalSession{}
	for _, meta := range list {
		if meta.Kind == termrec.KindDesktop || meta.StartedAt.After(to) || !meta.EndedAt.IsZero() && meta.EndedAt.Before(from) {
			continue
		}
		out = append(out, logaudit.TerminalSession{RecordingID: meta.ID, UserID: meta.UserID, StartedAt: meta.StartedAt, EndedAt: meta.EndedAt})
	}
	return out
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
	handler := &v8api.LogAuditHandler{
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
		Recording: func(id string) (v8api.RecordingRef, bool) {
			meta, _, err := s.services.TermRec.Get(id)
			if err != nil {
				return v8api.RecordingRef{}, false
			}
			return v8api.RecordingRef{ID: meta.ID, HostID: meta.HostID, UserID: meta.UserID, Username: meta.Username, StartedAt: meta.StartedAt, EndedAt: meta.EndedAt}, true
		},
	}
	if store := s.services.Inventory; store != nil {
		handler.Changes = store.ChangeLog()
	}
	return handler
}
