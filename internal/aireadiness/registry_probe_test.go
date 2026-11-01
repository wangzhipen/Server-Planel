package aireadiness

import (
	"context"
	"testing"
	"time"
)

func TestSlowHostDoesNotHoldUpTheAnswer(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	var clock = time.Now()
	calls := 0
	registry := NewRegistry(nil, Options{CacheTTL: time.Minute, Now: func() time.Time { return clock }, Probe: func(ctx context.Context, _, _, _ string) (HostSnapshot, error) {
		calls++
		if calls > 1 {
			<-release
		}
		return HostSnapshot{Present: true, Online: true, Reason: "probed"}, nil
	}})
	if got := registry.probed(context.Background(), "k", "u", "admin", "h"); got.Reason != "probed" {
		t.Fatalf("a quick first probe is waited for: %+v", got)
	}
	clock = clock.Add(2 * time.Minute)
	started := time.Now()
	if got := registry.probed(context.Background(), "k", "u", "admin", "h"); got.Reason != "probed" {
		t.Fatalf("the last known state stands in: %+v", got)
	}
	if time.Since(started) > 200*time.Millisecond {
		t.Fatalf("waited %s for a refresh", time.Since(started))
	}
}

func TestHostNeverProbedIsWaitedForBriefly(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	registry := NewRegistry(nil, Options{Probe: func(ctx context.Context, _, _, _ string) (HostSnapshot, error) {
		<-release
		return HostSnapshot{}, nil
	}})
	started := time.Now()
	got := registry.probed(context.Background(), "k", "u", "admin", "h")
	if elapsed := time.Since(started); elapsed > 3*firstProbeWait {
		t.Fatalf("waited %s", elapsed)
	}
	if !got.Online || len(got.Capabilities) != 0 {
		t.Fatalf("snapshot: %+v", got)
	}
}
