package hostconnection

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBuildTransportPlanOrdersDirectRelayAndSSH(t *testing.T) {
	plan, err := BuildTransportPlan("host-1", true, true, []string{"https://relay-a.example", "wss://relay-b.example"})
	if err != nil {
		t.Fatal(err)
	}
	want := []TransportKind{TransportDirectAgent, TransportRelayWSS, TransportRelayHTTPS, TransportRelayWSS, TransportRelayHTTPS, TransportHTTPSStream, TransportDirectSSH}
	if len(plan.Candidates) != len(want) {
		t.Fatalf("candidates=%v", plan.Candidates)
	}
	for i := range want {
		if plan.Candidates[i] != want[i] {
			t.Fatalf("candidate[%d]=%s want %s", i, plan.Candidates[i], want[i])
		}
	}
	if _, err := BuildTransportPlan("host-1", false, false, []string{"http://relay.example"}); err == nil {
		t.Fatal("insecure relay endpoint accepted")
	}
}

func TestLeaseGenerationAndOwnership(t *testing.T) {
	manager := NewLeaseManager(LeaseLimits{IdleTimeout: time.Minute, MaxLifetime: time.Hour, PerUser: 4, PerHost: 4, PerAgent: 4})
	now := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)
	manager.now = func() time.Time { return now }
	first, err := manager.Acquire(context.Background(), "user-1", "host-1", "agent-1", "terminal", "", TransportDirectAgent)
	if err != nil || first.Generation != 1 {
		t.Fatalf("first lease=%+v err=%v", first, err)
	}
	if err := manager.Transition("user-1", first.SessionID, LeaseOnline); err != nil {
		t.Fatal(err)
	}
	if err := manager.Heartbeat("other-user", first.SessionID, 1, 1); !errors.Is(err, ErrLeaseDenied) {
		t.Fatalf("cross-user heartbeat=%v", err)
	}
	second, err := manager.Acquire(context.Background(), "user-1", "host-1", "agent-1", "files", "", TransportRelayWSS)
	if err != nil || second.Generation != 2 {
		t.Fatalf("second lease=%+v err=%v", second, err)
	}
	if !manager.CloseGeneration("host-1", "agent-1", 1) {
		t.Fatal("generation 1 was not closed")
	}
	if _, err := manager.Get("user-1", second.SessionID); err != nil {
		t.Fatalf("generation 2 was closed by stale generation: %v", err)
	}
}

func TestLeaseExpiresOnIdleAndStateTransitionsAreClosed(t *testing.T) {
	manager := NewLeaseManager(LeaseLimits{IdleTimeout: time.Second, MaxLifetime: time.Hour})
	now := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)
	manager.now = func() time.Time { return now }
	lease, err := manager.Acquire(context.Background(), "u", "h", "a", "terminal", "", TransportRelayHTTPS)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Transition("u", lease.SessionID, LeaseOnline); err != nil {
		t.Fatal(err)
	}
	if err := manager.Transition("u", lease.SessionID, LeaseConnecting); !errors.Is(err, ErrLeaseState) {
		t.Fatalf("backward transition=%v", err)
	}
	now = now.Add(2 * time.Second)
	if _, err := manager.Get("u", lease.SessionID); !errors.Is(err, ErrLeaseNotFound) {
		t.Fatalf("expired lease=%v", err)
	}
}

func TestBackoffIsBoundedAndJittered(t *testing.T) {
	backoff := Backoff{Base: time.Second, Max: 8 * time.Second, Jitter: func() float64 { return 1 }}
	if got := backoff.Delay(0); got != 1250*time.Millisecond {
		t.Fatalf("initial delay=%v", got)
	}
	if got := backoff.Delay(10); got != 8*time.Second {
		t.Fatalf("max delay=%v", got)
	}
}
