package agentsession

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"testing"
	"time"
)

type testHosts struct {
	host hosts.Host
	err  error
}

func (h testHosts) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	if h.err != nil || id != h.host.ID {
		return hosts.Host{}, errors.New("denied")
	}
	return h.host, nil
}

type testAgents struct {
	record agent.Record
	err    error
}

func (a testAgents) ByHost(context.Context, string) (agent.Record, error) { return a.record, a.err }
func TestOpenAuthorizesAndIsolatesAgentSession(t *testing.T) {
	m := New(testHosts{host: hosts.Host{ID: "h", ConnectionMode: "agent", Enabled: true}}, testAgents{record: agent.Record{AgentID: "a", Status: "online"}})
	now := time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	s, err := m.Open(context.Background(), hosts.User{ID: "u", Role: "member"}, "h", PowerShell)
	if err != nil || s.AgentID != "a" {
		t.Fatalf("open=%#v %v", s, err)
	}
	if _, err = m.Get("other", s.ID); !errors.Is(err, ErrDenied) {
		t.Fatalf("cross-user=%v", err)
	}
	m.CloseAgent("a")
	if _, err = m.Get("u", s.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("closed=%v", err)
	}
}
func TestOpenRejectsOfflineAndInvalidPurpose(t *testing.T) {
	m := New(testHosts{host: hosts.Host{ID: "h", ConnectionMode: "agent", Enabled: true}}, testAgents{record: agent.Record{AgentID: "a", Status: "offline"}})
	if _, err := m.Open(context.Background(), hosts.User{ID: "u"}, "h", PowerShell); !errors.Is(err, ErrOffline) {
		t.Fatalf("offline=%v", err)
	}
	if _, err := m.Open(context.Background(), hosts.User{ID: "u"}, "h", Purpose("x")); !errors.Is(err, ErrInvalidPurpose) {
		t.Fatalf("purpose=%v", err)
	}
}

func TestDesktopGenerationIncrementsPerHostAgent(t *testing.T) {
	m := New(testHosts{host: hosts.Host{ID: "h", ConnectionMode: "agent", Enabled: true}}, testAgents{record: agent.Record{AgentID: "a", Status: "online"}})
	first, err := m.Open(context.Background(), hosts.User{ID: "u"}, "h", VNC)
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.Open(context.Background(), hosts.User{ID: "u"}, "h", VNC)
	if err != nil {
		t.Fatal(err)
	}
	if first.Generation != 1 || second.Generation != 2 {
		t.Fatalf("desktop generations=%d,%d", first.Generation, second.Generation)
	}
}

func TestSessionCarriesTheRequestThatOpenedIt(t *testing.T) {
	m := New(testHosts{host: hosts.Host{ID: "h", ConnectionMode: "agent", Enabled: true}}, testAgents{record: agent.Record{AgentID: "a", Status: "online"}})
	ctx := logctx.With(context.Background(), logctx.Fields{RequestID: "req-0011aabb"})
	s, err := m.Open(ctx, hosts.User{ID: "u"}, "h", Docker)
	if err != nil || s.RequestID != "req-0011aabb" {
		t.Fatalf("session %#v %v", s, err)
	}
	plain, err := m.Open(context.Background(), hosts.User{ID: "u"}, "h", Docker)
	if err != nil || plain.RequestID != plain.ID {
		t.Fatalf("without a request the session ID stands in: %#v %v", plain, err)
	}
}
