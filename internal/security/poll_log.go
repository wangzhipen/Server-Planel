package security

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"
)

// pollFailures remembers the last background-poll failure per host so an
// offline Agent is reported once an hour, not on every 30-second poll.
var pollFailures = struct {
	sync.Mutex
	last map[string]pollFailure
}{last: map[string]pollFailure{}}

type pollFailure struct {
	message string
	at      time.Time
}

func logPollFailure(kind, hostID string, err error) {
	if err == nil {
		pollFailures.Lock()
		delete(pollFailures.last, kind+" "+hostID)
		pollFailures.Unlock()
		return
	}
	key, message, now := kind+" "+hostID, err.Error(), time.Now()
	pollFailures.Lock()
	previous, seen := pollFailures.last[key]
	quiet := seen && previous.message == message && now.Sub(previous.at) < time.Hour
	if !quiet {
		pollFailures.last[key] = pollFailure{message: message, at: now}
	}
	pollFailures.Unlock()
	if !quiet {
		log.Printf("security: %s poll %s: %v", kind, hostID, err)
	}
}

// agentOffline reports whether the host's Agent is known to be offline, so
// background polls skip it instead of each waiting out a timeout. Hosts
// without an Agent record (direct SSH) are never skipped.
func (s *Service) agentOffline(ctx context.Context, hostID string) bool {
	if s.Agent == nil {
		return false
	}
	info, err := s.Agent(ctx, hostID)
	return err == nil && info.Status == "offline"
}

var errHostOffline = errors.New("host agent is offline")
