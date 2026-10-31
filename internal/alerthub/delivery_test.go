package alerthub

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func waitFor(t *testing.T, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFailedDeliveryIsNotCountedAsToldAndIsRetried(t *testing.T) {
	previous := deliveryRetries
	deliveryRetries = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { deliveryRetries = previous }()
	var attempts, failing atomic.Int32
	failing.Store(1)
	hub := &Hub{Store: NewMemoryStore(), Send: func(message Message) int {
		attempts.Add(1)
		var err error
		if failing.Load() == 1 {
			err = errors.New("channel is down")
		}
		go message.Done("c1", "channel", err)
		return 1
	}}
	ctx := context.Background()
	decision := hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu", Level: Critical, Title: "CPU"})
	id := decision.EventID
	// All retries fail: marked so the page can say it.
	waitFor(t, "the failure to be recorded", func() bool {
		event, err := hub.Get(ctx, id)
		return err == nil && event.Suppressed == "undelivered" && event.NotifiedAt == nil
	})
	if got := attempts.Load(); got != 3 {
		t.Fatalf("attempts=%d", got)
	}
	// A later repeat is not merged away, and once it works the alert counts as told.
	failing.Store(0)
	hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu", Level: Critical, Title: "CPU"})
	if got := attempts.Load(); got != 4 {
		t.Fatalf("the repeat must be sent: attempts=%d", got)
	}
	event, _ := hub.Get(ctx, id)
	if event.NotifiedAt == nil {
		t.Fatal("a delivered alert counts as told")
	}
}

func TestRetryStopsWhenTheAlertIsOver(t *testing.T) {
	previous := deliveryRetries
	deliveryRetries = []time.Duration{50 * time.Millisecond}
	defer func() { deliveryRetries = previous }()
	var attempts atomic.Int32
	hub := &Hub{Store: NewMemoryStore(), Send: func(message Message) int {
		attempts.Add(1)
		go message.Done("c1", "channel", errors.New("down"))
		return 1
	}}
	ctx := context.Background()
	decision := hub.Fire(ctx, Signal{Source: "monitor", Key: "disk", Level: Critical, Title: "Disk"})
	if _, err := hub.Acknowledge(ctx, decision.EventID, "admin"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if got := attempts.Load(); got != 1 {
		t.Fatalf("attempts=%d", got)
	}
}
