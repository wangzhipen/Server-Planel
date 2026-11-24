package web

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/blackbox"
)

// The black box (O2): Agents upload sealed windows of per-second readings
// on their 20-second check-in, and pick up the seal requests the panel has
// queued for them (an alert firing, a person pressing "seal now").

func (s *Server) blackboxStore() *blackbox.Store {
	if s.services.Blackbox == nil && s.services.Database != nil {
		s.services.Blackbox = blackbox.NewStore(s.services.Database)
	}
	return s.services.Blackbox
}

func (s *Server) agentBlackbox(writer http.ResponseWriter, request *http.Request) {
	store := s.blackboxStore()
	if request.Method != http.MethodPost || store == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "black box unavailable")
		return
	}
	var payload protocol.BlackboxRequest
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid black box envelope")
		return
	}
	if _, record, ok := s.authenticatedAgentRecord(request, payload.Envelope); !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	} else if !hasAgentCapability(record.Identity.Capabilities, "blackbox") {
		writeAPIError(writer, http.StatusForbidden, "agent black box capability is not registered")
		return
	}
	ctx := request.Context()
	response := protocol.BlackboxResponse{Success: true}
	if len(payload.Segment) > 0 {
		var segment blackbox.Segment
		if json.Unmarshal(payload.Segment, &segment) != nil || segment.Check() != nil {
			response.Rejected = true
		} else if _, err := store.Save(ctx, payload.HostID, segment); err != nil {
			log.Printf("black box: %s: %v", payload.HostID, err)
		} else {
			response.Stored = true
		}
	}
	if requests, err := store.TakeRequests(ctx, payload.HostID); err == nil {
		for _, item := range requests {
			response.Requests = append(response.Requests, protocol.BlackboxSealRequest{Reason: item.Reason, Detail: item.Detail, At: item.At.UTC().Format(time.RFC3339)})
		}
	}
	_ = json.NewEncoder(writer).Encode(response)
}

// requestBlackboxSeal queues a seal for a host whose Agent keeps a black
// box; other hosts are left alone.
func (s *Server) requestBlackboxSeal(ctx context.Context, hostID, reason, detail string, at time.Time) error {
	store := s.blackboxStore()
	if store == nil || hostID == "" {
		return errors.New("black box unavailable")
	}
	if !s.hostHasBlackbox(ctx, hostID) {
		return errBlackboxUnsupported
	}
	return store.RequestSeal(ctx, hostID, blackbox.SealRequest{Reason: reason, Detail: detail, At: at})
}

var errBlackboxUnsupported = errors.New("this host's Agent has no black box")

func (s *Server) hostHasBlackbox(ctx context.Context, hostID string) bool {
	if s.services.Agents == nil {
		return false
	}
	record, err := s.services.Agents.ByHost(ctx, hostID)
	return err == nil && hasAgentCapability(record.Identity.Capabilities, "blackbox")
}
