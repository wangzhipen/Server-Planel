package relay

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func newTestBroker(t *testing.T) *Broker {
	t.Helper()
	broker, err := NewBroker(Limits{IdleTimeout: time.Minute, MaxLifetime: time.Hour, QueueSize: 1}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}, {NodeID: "secondary", URL: "wss://relay-2.example"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)
	broker.now = func() time.Time { return now }
	if err := broker.RegisterAgent("agent-1", "host-1", "machine-1", "secret", "primary"); err != nil {
		t.Fatal(err)
	}
	if _, err := broker.AttachAgent("agent-1", "host-1", "secret"); err != nil {
		t.Fatal(err)
	}
	return broker
}

func TestBrokerRejectsDuplicateIdentityAndRotatesCredentials(t *testing.T) {
	broker := newTestBroker(t)
	if err := broker.RegisterAgent("agent-2", "host-2", "machine-1", "other", "primary"); !errors.Is(err, ErrDuplicateIdentity) {
		t.Fatalf("duplicate identity error=%v", err)
	}
	credential, err := broker.RotateAgentCredential("agent-1", "host-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := broker.AuthenticateAgent("agent-1", "host-1", "secret"); !errors.Is(err, ErrCredentialRejected) {
		t.Fatalf("old credential accepted: %v", err)
	}
	if _, err := broker.AuthenticateAgent("agent-1", "host-1", credential); err != nil {
		t.Fatalf("rotated credential rejected: %v", err)
	}
	if err := broker.RevokeAgent("agent-1", "host-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := broker.AuthenticateAgent("agent-1", "host-1", credential); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked credential error=%v", err)
	}
	if err := broker.RegisterAgent("agent-1", "host-1", "machine-1", "replacement", "primary"); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked identity was re-registered: %v", err)
	}
}

func TestBrokerGenerationAndSessionOwnership(t *testing.T) {
	broker := newTestBroker(t)
	firstGeneration, err := broker.AttachAgent("agent-1", "host-1", "secret")
	if err != nil || firstGeneration != 2 {
		t.Fatalf("generation=%d err=%v", firstGeneration, err)
	}
	// The first socket is stale now; it must not detach the new generation.
	if broker.DetachAgent("agent-1", 1) {
		t.Fatal("stale generation detached active agent")
	}
	session, err := broker.OpenSession(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "terminal", "", hostconnection.TransportRelayWSS)
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.Send(ActorPanel, "other-user", session.SessionID, []byte("no")); !errors.Is(err, ErrSessionOwnership) {
		t.Fatalf("cross-user send=%v", err)
	}
	if err := broker.Send(ActorPanel, "user-1", session.SessionID, []byte("input")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	payload, err := broker.Receive(ctx, ActorAgent, "agent-1", session.SessionID)
	if err != nil || string(payload) != "input" {
		t.Fatalf("agent receive=%q err=%v", payload, err)
	}
	if err := broker.Send(ActorAgent, "agent-1", session.SessionID, []byte("output")); err != nil {
		t.Fatal(err)
	}
	payload, err = broker.Receive(ctx, ActorPanel, "user-1", session.SessionID)
	if err != nil || string(payload) != "output" {
		t.Fatalf("panel receive=%q err=%v", payload, err)
	}
}

func TestBrokerCloseRejectsStaleDesktopSessionGeneration(t *testing.T) {
	broker := newTestBroker(t)
	first, err := broker.OpenSessionWithGeneration(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "127.0.0.1:5900", hostconnection.TransportRelayWSS, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.CloseWithGeneration(ActorPanel, "user-1", first.SessionID, 2); !errors.Is(err, ErrSessionOwnership) {
		t.Fatalf("stale generation close=%v", err)
	}
	if got := len(broker.Sessions()); got != 1 {
		t.Fatalf("stale generation removed active session: %d", got)
	}
	if err := broker.CloseWithGeneration(ActorPanel, "user-1", first.SessionID, 1); err != nil {
		t.Fatalf("current generation close=%v", err)
	}
}

func TestBrokerBlocksTargetPolicyAndFlowOverflow(t *testing.T) {
	broker := newTestBroker(t)
	if _, err := broker.OpenSession(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "tcp", "169.254.169.254:80", hostconnection.TransportRelayWSS); remote.NetworkCode(err) != remote.ACLDenied {
		t.Fatalf("metadata target error=%v", err)
	}
	session, err := broker.OpenSession(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "terminal", "", hostconnection.TransportRelayWSS)
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.Send(ActorPanel, "user-1", session.SessionID, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := broker.Send(ActorPanel, "user-1", session.SessionID, []byte("two")); !errors.Is(err, ErrFlowControl) {
		t.Fatalf("queue overflow=%v", err)
	}
	snapshot := broker.Sessions()
	if len(snapshot) != 1 || snapshot[0].TXBytes != uint64(len("one")) || snapshot[0].RXBytes != 0 {
		t.Fatalf("rejected frame changed counters: %#v", snapshot)
	}
	if err := broker.Heartbeat(ActorPanel, "user-1", session.SessionID); err != nil {
		t.Fatal(err)
	}
	snapshot = broker.Sessions()
	if snapshot[0].LastHeartbeatAt.IsZero() {
		t.Fatal("heartbeat was not recorded")
	}
}

func TestBrokerLANDesktopTargetPolicy(t *testing.T) {
	broker := newTestBroker(t)
	if _, err := broker.OpenSessionWithGenerationMode(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "192.168.64.125:5901", "", hostconnection.TransportRelayWSS, 1); remote.NetworkCode(err) != remote.ACLDenied {
		t.Fatalf("private target accepted without LAN mode: %v", err)
	}
	session, err := broker.OpenSessionWithGenerationMode(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "192.168.64.125:5901", "lan", hostconnection.TransportRelayWSS, 1)
	if err != nil {
		t.Fatalf("LAN desktop target rejected: %v", err)
	}
	if err := broker.Close(ActorPanel, "user-1", session.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := broker.OpenSessionWithGenerationMode(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "192.168.64.125:22", "lan", hostconnection.TransportRelayWSS, 1); remote.NetworkCode(err) != remote.ACLDenied {
		t.Fatalf("non-desktop port accepted for LAN VNC: %v", err)
	}
}

func TestBrokerDesktopQueueAccommodatesFullFramebufferBurst(t *testing.T) {
	broker := newTestBroker(t)
	session, err := broker.OpenSession(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "127.0.0.1:5900", hostconnection.TransportRelayWSS)
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 64*1024)
	for i := 0; i < 128; i++ {
		if err := broker.Send(ActorAgent, "agent-1", session.SessionID, chunk); err != nil {
			t.Fatalf("frame %d rejected during framebuffer burst: %v", i, err)
		}
	}
	if err := broker.Send(ActorAgent, "agent-1", session.SessionID, chunk); err != nil {
		t.Fatalf("desktop queue rejected the next bounded frame: %v", err)
	}
	if got := broker.QueueDepth(); got != 129 {
		t.Fatalf("queue depth=%d want 129", got)
	}
}
