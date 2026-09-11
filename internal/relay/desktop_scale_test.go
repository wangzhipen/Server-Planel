package relay

import (
	"context"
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
