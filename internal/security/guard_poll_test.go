package security

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestGuardPollSkipsRemovedHostsAndBacksOffWhenSudoIsRefused(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	for _, id := range []string{"web01", "web02", "removed", "disabled"} {
		service.updateGuardHost(ctx, id, func(host *GuardHost) { host.Watch = true })
	}
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{{ID: "web01", Enabled: true}, {ID: "web02", Enabled: true}, {ID: "disabled"}}
	}
	var mu sync.Mutex
	calls := map[string]int{}
	service.Runner = func(_ context.Context, hostID, _ string, _ time.Duration) (string, int, error) {
		mu.Lock()
		calls[hostID]++
		mu.Unlock()
		if hostID == "web02" {
			return `sudo: The "no new privileges" flag is set, which prevents sudo from running as root.`, 1, nil
		}
		return "SIZE\t0\n", 0, nil
	}
	poll := func() {
		service.pollAllGuard(ctx, Settings{})
		guardPolling.Lock() // wait for the background round
		guardPolling.Unlock()
	}
	t.Cleanup(func() { noteRootRefused("web02", nil, time.Time{}) })

	poll()
	if calls["removed"] != 0 || calls["disabled"] != 0 {
		t.Fatalf("removed or disabled host polled: %v", calls)
	}
	if calls["web01"] == 0 || calls["web02"] == 0 {
		t.Fatalf("managed hosts not polled: %v", calls)
	}
	if _, err := service.guard(ctx, "web02", "status", time.Second); !errors.Is(err, ErrNoRoot) {
		t.Fatalf("sudo refusal reported as %v", err)
	}
	before, web01 := calls["web02"], calls["web01"]
	poll()
	if calls["web01"] != web01 {
		t.Fatalf("polled twice within a minute: %v", calls)
	}
	service.state().lastGuard = time.Time{}
	poll()
	if calls["web02"] != before {
		t.Fatalf("host with refused sudo polled again within the back-off: %v", calls)
	}
}
