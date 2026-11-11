package agentclient

import (
	"log"
	"strings"
	"sync"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// The panel opens each session with the ID of the request that asked for it.
// The Agent keeps that ID per session and writes it on every failure it
// reports, so one request ID finds the panel's lines and the Agent's
// (journalctl -u server-panel-agent-v8 | grep <id>).

type sessionRequest struct {
	requestID string
	purpose   string
}

type requestBook struct {
	mu       sync.Mutex
	sessions map[string]sessionRequest
}

const maxRequestBook = 4096

var sessionRequests = &requestBook{sessions: map[string]sessionRequest{}}

func (b *requestBook) note(frame protocol.TunnelFrame) {
	if frame.SessionID == "" || frame.RequestID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.sessions) >= maxRequestBook {
		// A session the panel never closed; start over rather than grow.
		b.sessions = map[string]sessionRequest{}
	}
	b.sessions[frame.SessionID] = sessionRequest{requestID: frame.RequestID, purpose: frame.Purpose}
}

func (b *requestBook) forget(sessionID string) {
	b.mu.Lock()
	delete(b.sessions, sessionID)
	b.mu.Unlock()
}

func (b *requestBook) lookup(sessionID string) (sessionRequest, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	request, ok := b.sessions[sessionID]
	return request, ok
}

// trackRequests notes an opening session and returns a send that stamps
// error frames with the session's request ID and logs them.
func trackRequests(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) func(protocol.TunnelFrame) error {
	switch frame.Type {
	case "open":
		sessionRequests.note(frame)
	case "close":
		sessionRequests.forget(frame.SessionID)
	}
	return func(out protocol.TunnelFrame) error {
		if out.Type == "error" || out.Type == "closed" {
			sessionID := out.SessionID
			if sessionID == "" {
				sessionID = frame.SessionID
			}
			request, known := sessionRequests.lookup(sessionID)
			if out.Type == "error" {
				if out.RequestID == "" && known {
					out.RequestID = request.requestID
				}
				log.Printf("operation failed: purpose=%s session=%s request_id=%s error=%q", request.purpose, sessionID, request.requestID, logSafe(out.Error))
			} else {
				sessionRequests.forget(sessionID)
			}
		}
		return send(out)
	}
}

// logSafe bounds an error for one log line.
func logSafe(message string) string {
	message = strings.TrimSpace(message)
	if len(message) > 300 {
		message = message[:300] + "..."
	}
	return message
}
