package relay

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func newDesktopScaleBroker(t *testing.T) *Broker {
	t.Helper()
	broker, err := NewBroker(Limits{
		IdleTimeout: time.Minute,
		MaxLifetime: time.Hour,
		PerUser:     64,
		PerHost:     64,
		PerAgent:    64,
		QueueSize:   256,
	}, remote.DefaultTargetPolicy(), []Endpoint{{NodeID: "primary", URL: "https://relay.example"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.RegisterAgent("agent-1", "host-1", "machine-1", "secret", "primary"); err != nil {
		t.Fatal(err)
	}
	if _, err := broker.AttachAgent("agent-1", "host-1", "secret"); err != nil {
		t.Fatal(err)
	}
	return broker
}

// TestDesktopScaleFixtures exercises the same Broker seam used by the V8
// Panel/Relay/Agent desktop path. It keeps the scale gate deterministic and
// disposable while asserting both directions, bounded queues and cleanup at
// 1/5/10/20 concurrent streaming sessions.
func TestDesktopScaleFixtures(t *testing.T) {
	for _, size := range []int{1, 5, 10, 20} {
		broker := newDesktopScaleBroker(t)
		before := runtime.NumGoroutine()
		var memBefore runtime.MemStats
		runtime.ReadMemStats(&memBefore)
		sessions := make([]Session, 0, size)
		for i := 0; i < size; i++ {
			session, err := broker.OpenSession(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "127.0.0.1:5900", hostconnection.TransportRelayWSS)
			if err != nil {
				t.Fatalf("scale=%d open session %d: %v", size, i, err)
			}
			sessions = append(sessions, session)
		}
		payload := []byte("desktop-scale-frame")
		for _, session := range sessions {
			if err := broker.Send(ActorPanel, "user-1", session.SessionID, payload); err != nil {
				t.Fatalf("scale=%d panel send: %v", size, err)
			}
			if _, err := broker.Receive(context.Background(), ActorAgent, "agent-1", session.SessionID); err != nil {
				t.Fatalf("scale=%d agent receive: %v", size, err)
			}
			if err := broker.Send(ActorAgent, "agent-1", session.SessionID, payload); err != nil {
				t.Fatalf("scale=%d agent send: %v", size, err)
			}
			if _, err := broker.Receive(context.Background(), ActorPanel, "user-1", session.SessionID); err != nil {
				t.Fatalf("scale=%d panel receive: %v", size, err)
			}
		}
		for _, session := range sessions {
			if err := broker.Close(ActorPanel, "user-1", session.SessionID); err != nil {
				t.Fatalf("scale=%d close: %v", size, err)
			}
		}
		if got := len(broker.Sessions()); got != 0 {
			t.Fatalf("scale=%d sessions retained=%d", size, got)
		}
		if got := broker.QueueDepth(); got != 0 {
			t.Fatalf("scale=%d queue depth=%d", size, got)
		}
		var memAfter runtime.MemStats
		runtime.ReadMemStats(&memAfter)
		t.Logf("desktop_scale size=%d goroutines_before=%d goroutines_after=%d alloc_delta=%d queue_depth=%d", size, before, runtime.NumGoroutine(), memAfter.Alloc-memBefore.Alloc, broker.DesktopQueueDepth())
	}
}

func TestDesktopRapidCancel(t *testing.T) {
	broker := newDesktopScaleBroker(t)
	for i := 0; i < 50; i++ {
		session, err := broker.OpenSession(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "127.0.0.1:5900", hostconnection.TransportRelayWSS)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		if err := broker.CloseWithGeneration(ActorPanel, "user-1", session.SessionID, session.Generation); err != nil {
			t.Fatalf("cancel %d: %v", i, err)
		}
	}
	if sessions := broker.Sessions(); len(sessions) != 0 {
		t.Fatalf("rapid cancel retained %d sessions", len(sessions))
	}
	if broker.QueueDepth() != 0 || broker.DesktopQueueDepth() != 0 {
		t.Fatalf("rapid cancel retained queue depth=%d desktop=%d", broker.QueueDepth(), broker.DesktopQueueDepth())
	}
}

func TestDesktopLateOldGenerationFrame(t *testing.T) {
	broker := newDesktopScaleBroker(t)
	old, err := broker.OpenSessionWithGeneration(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "127.0.0.1:5900", hostconnection.TransportRelayWSS, 11)
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.CloseWithGeneration(ActorPanel, "user-1", old.SessionID, old.Generation); err != nil {
		t.Fatal(err)
	}
	current, err := broker.OpenSessionWithGeneration(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "127.0.0.1:5900", hostconnection.TransportRelayWSS, 12)
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.Send(ActorAgent, "agent-1", old.SessionID, []byte("late-old-frame")); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("late frame error=%v", err)
	}
	if err := broker.Send(ActorPanel, "user-1", current.SessionID, []byte("current")); err != nil {
		t.Fatal(err)
	}
	payload, err := broker.Receive(context.Background(), ActorAgent, "agent-1", current.SessionID)
	if err != nil || string(payload) != "current" {
		t.Fatalf("current session payload=%q err=%v", payload, err)
	}
	_ = broker.CloseWithGeneration(ActorPanel, "user-1", current.SessionID, current.Generation)
}

func TestDesktopLateOldClose(t *testing.T) {
	broker := newDesktopScaleBroker(t)
	old, err := broker.OpenSessionWithGeneration(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "127.0.0.1:5900", hostconnection.TransportRelayWSS, 21)
	if err != nil {
		t.Fatal(err)
	}
	current, err := broker.OpenSessionWithGeneration(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "127.0.0.1:5900", hostconnection.TransportRelayWSS, 22)
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.CloseWithGeneration(ActorPanel, "user-1", current.SessionID, old.Generation); !errors.Is(err, ErrSessionOwnership) {
		t.Fatalf("late close error=%v", err)
	}
	if got := broker.SessionGeneration(current.SessionID); got != current.Generation {
		t.Fatalf("current generation=%d want %d", got, current.Generation)
	}
	_ = broker.CloseWithGeneration(ActorPanel, "user-1", current.SessionID, current.Generation)
}

func TestDesktopRelayDisconnectCancel(t *testing.T) {
	broker := newDesktopScaleBroker(t)
	currentGeneration, err := broker.AttachAgent("agent-1", "host-1", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := broker.OpenSession(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "127.0.0.1:5900", hostconnection.TransportRelayWSS); err != nil {
		t.Fatal(err)
	}
	if !broker.DetachAgent("agent-1", currentGeneration) {
		t.Fatal("relay disconnect did not detach agent")
	}
	if len(broker.Sessions()) != 0 || broker.QueueDepth() != 0 {
		t.Fatalf("relay disconnect retained sessions=%d queue=%d", len(broker.Sessions()), broker.QueueDepth())
	}
}

func TestDesktopAgentGenerationRecovery(t *testing.T) {
	broker := newDesktopScaleBroker(t)
	first, err := broker.AttachAgent("agent-1", "host-1", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if !broker.DetachAgent("agent-1", first) {
		t.Fatal("first generation did not detach")
	}
	second, err := broker.AttachAgent("agent-1", "host-1", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if second <= first {
		t.Fatalf("generation did not advance first=%d second=%d", first, second)
	}
	if broker.DetachAgent("agent-1", first) {
		t.Fatal("stale generation detached recovered agent")
	}
	if !broker.DetachAgent("agent-1", second) {
		t.Fatal("current generation did not detach")
	}
}

func TestDesktopSlowConsumerCleanup(t *testing.T) {
	broker := newDesktopScaleBroker(t)
	session, err := broker.OpenSession(context.Background(), ActorPanel, "user-1", "host-1", "agent-1", "vnc", "127.0.0.1:5900", hostconnection.TransportRelayWSS)
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 64*1024)
	rejected := false
	for i := 0; i < 512; i++ {
		if err := broker.Send(ActorAgent, "agent-1", session.SessionID, chunk); err != nil {
			rejected = errors.Is(err, ErrFlowControl)
			break
		}
	}
	if !rejected {
		t.Fatal("slow consumer never reached bounded backpressure")
	}
	if err := broker.CloseWithGeneration(ActorPanel, "user-1", session.SessionID, session.Generation); err != nil {
		t.Fatal(err)
	}
	if broker.QueueDepth() != 0 || broker.DesktopQueueDepth() != 0 || len(broker.Sessions()) != 0 {
		t.Fatalf("slow consumer cleanup retained sessions=%d queue=%d desktop=%d", len(broker.Sessions()), broker.QueueDepth(), broker.DesktopQueueDepth())
	}
}
