package agent

import (
	"context"
	"sync"
	"time"
)

// directProbeTTL bounds how long a Direct SSH probe answers capability and
// workspace reads without refreshing. Every host page asks for both, so
// without the cache each navigation paid for a fresh monitoring sample and
// package inventory over SSH (several seconds on a remote cloud host).
const directProbeTTL = 30 * time.Second

// directProbeMaxStale is how long an older probe may still answer at once
// while a background refresh runs. A failed refresh drops the entry, so an
// unreachable host surfaces on the next request instead of looking online.
const directProbeMaxStale = 5 * time.Minute

// directProbeTimeout keeps a shared probe alive when the request that started
// it goes away, while still bounding it.
const directProbeTimeout = 45 * time.Second

type probeEntry struct {
	value      any
	at         time.Time
	ready      bool
	loading    chan struct{} // non-nil while a load runs
	loadErr    error
	refreshing bool
}

type probeCache struct {
	mu      sync.Mutex
	entries map[string]*probeEntry
	now     func() time.Time
}

func newProbeCache() *probeCache {
	return &probeCache{entries: map[string]*probeEntry{}, now: time.Now}
}

// get returns a fresh or recently stale value (refreshing it in the
// background), or runs load once for all concurrent callers.
func (c *probeCache) get(ctx context.Context, key string, load func(context.Context) (any, error)) (any, error) {
	c.mu.Lock()
	entry := c.entries[key]
	if entry != nil && entry.ready {
		age := c.now().Sub(entry.at)
		if age < directProbeTTL {
			c.mu.Unlock()
			return entry.value, nil
		}
		if age < directProbeMaxStale {
			if !entry.refreshing {
				entry.refreshing = true
				go c.run(ctx, key, entry, load)
			}
			value := entry.value
			c.mu.Unlock()
			return value, nil
		}
	}
	if entry == nil || entry.loading == nil {
		entry = &probeEntry{loading: make(chan struct{})}
		c.entries[key] = entry
		go c.run(ctx, key, entry, load)
	}
	loading := entry.loading
	c.mu.Unlock()
	select {
	case <-loading:
		c.mu.Lock()
		value, err := entry.value, entry.loadErr
		c.mu.Unlock()
		return value, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *probeCache) run(ctx context.Context, key string, entry *probeEntry, load func(context.Context) (any, error)) {
	probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), directProbeTimeout)
	defer cancel()
	value, err := load(probeCtx)
	c.mu.Lock()
	defer c.mu.Unlock()
	entry.refreshing = false
	if err == nil {
		entry.value, entry.at, entry.ready = value, c.now(), true
	} else {
		entry.loadErr = err
		if c.entries[key] == entry {
			delete(c.entries, key)
		}
	}
	if entry.loading != nil {
		close(entry.loading)
		entry.loading = nil
	}
}
