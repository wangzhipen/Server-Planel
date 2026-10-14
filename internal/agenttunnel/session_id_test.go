package agenttunnel

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
)

func TestChannelSessionIDCoversRelayChannels(t *testing.T) {
	relayed := &Channel{relay: &relayChannel{session: agentsession.Session{ID: "relay-1"}}}
	direct := &Channel{value: &channel{session: agentsession.Session{ID: "direct-1"}}}
	var missing *Channel
	if relayed.SessionID() != "relay-1" || direct.SessionID() != "direct-1" || missing.SessionID() != "" {
		t.Fatalf("session ids: %q %q %q", relayed.SessionID(), direct.SessionID(), missing.SessionID())
	}
}
