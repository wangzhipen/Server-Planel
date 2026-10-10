package agenttunnel

import (
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"testing"
)

func TestObservedHostDoesNotInventRelayAuthentication(t *testing.T) {
	relay := &RelayClient{endpoints: []string{"wss://configured.invalid"}, channels: map[string]*relayChannel{}}
	m := New(nil, nil)
	m.SetRelayConnector(relay)
	authenticated, count, configured := m.ObservedHost("alice", "host-a", "agent-a")
	if authenticated || count != 0 || !configured {
		t.Fatalf("configured relay counted as live: %v %d %v", authenticated, count, configured)
	}
	relay.channels["a"] = &relayChannel{session: agentsession.Session{UserID: "alice", HostID: "host-a", AgentID: "agent-a"}, done: make(chan struct{})}
	relay.channels["b"] = &relayChannel{session: agentsession.Session{UserID: "bob", HostID: "host-a", AgentID: "agent-a"}, done: make(chan struct{})}
	authenticated, count, _ = m.ObservedHost("alice", "host-a", "agent-a")
	if !authenticated || count != 1 {
		t.Fatalf("scoped observation: %v %d", authenticated, count)
	}
	authenticated, count, _ = m.ObservedHost("alice", "host-b", "agent-a")
	if authenticated || count != 0 {
		t.Fatal("other host leaked")
	}
	close(relay.channels["a"].done)
	authenticated, count, _ = m.ObservedHost("alice", "host-a", "agent-a")
	if authenticated || count != 0 {
		t.Fatal("closed channel counted")
	}
}
