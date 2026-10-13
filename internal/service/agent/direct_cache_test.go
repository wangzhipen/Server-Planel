package agent

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProbeCacheSharesConcurrentLoadsAndExpires(t *testing.T) {
	cache := newProbeCache()
	var clock atomic.Int64
	cache.now = func() time.Time { return time.Unix(0, clock.Load()) }
	advance := func(d time.Duration) { clock.Add(int64(d)) }
	var calls atomic.Int32
	release := make(chan struct{})
	load := func(context.Context) (any, error) {
		if calls.Add(1) == 1 {
			<-release
		}
		return "sample", nil
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if value, err := cache.get(context.Background(), "k", load); err != nil || value != "sample" {
				t.Errorf("got %v, %v", value, err)
			}
		}()
	}
	for !cache.inflight("k") {
		time.Sleep(time.Millisecond)
	}
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("concurrent callers ran %d probes, want 1", calls.Load())
	}
	if _, err := cache.get(context.Background(), "k", load); err != nil || calls.Load() != 1 {
		t.Fatalf("fresh entry was not reused: calls=%d err=%v", calls.Load(), err)
	}
	// Past the TTL the old value answers at once and one refresh runs behind it.
	advance(directProbeTTL)
	if value, err := cache.get(context.Background(), "k", load); err != nil || value != "sample" {
		t.Fatalf("stale entry was not served: %v %v", value, err)
	}
	for !cache.settled("k") || calls.Load() != 2 {
		time.Sleep(time.Millisecond)
	}
	// Too old to serve: the caller waits for a fresh probe.
	advance(directProbeMaxStale)
	if _, err := cache.get(context.Background(), "k", load); err != nil || calls.Load() != 3 {
		t.Fatalf("over-stale entry was reused: calls=%d err=%v", calls.Load(), err)
	}
}

func TestProbeCacheDoesNotKeepFailures(t *testing.T) {
	cache := newProbeCache()
	fail := errors.New("ssh refused")
	if _, err := cache.get(context.Background(), "k", func(context.Context) (any, error) { return nil, fail }); !errors.Is(err, fail) {
		t.Fatalf("err = %v", err)
	}
	value, err := cache.get(context.Background(), "k", func(context.Context) (any, error) { return "ok", nil })
	if err != nil || value != "ok" {
		t.Fatalf("failure was cached: %v, %v", value, err)
	}
}

func TestProbeCacheSurvivesCallerCancellation(t *testing.T) {
	cache := newProbeCache()
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	go func() {
		for !cache.inflight("k") {
			time.Sleep(time.Millisecond)
		}
		cancel()
		close(release)
	}()
	if _, err := cache.get(ctx, "k", func(probeCtx context.Context) (any, error) {
		<-release
		return "late", probeCtx.Err()
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller err = %v", err)
	}
	value, err := cache.get(context.Background(), "k", func(context.Context) (any, error) { return "again", nil })
	if err != nil || (value != "late" && value != "again") {
		t.Fatalf("probe did not finish for the next caller: %v, %v", value, err)
	}
}

// inflight reports whether a probe for key has started.
func (c *probeCache) inflight(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.entries[key]
	return ok
}

// settled reports whether no load or refresh is running for key.
func (c *probeCache) settled(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	return entry != nil && entry.loading == nil && !entry.refreshing
}
