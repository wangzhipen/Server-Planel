package agent

import (
	"context"
	"sync"
	"time"
)

// directProbeTTL bounds how long a Direct SSH probe answers capability and
// workspace reads. Every host page asks for both, so without the cache each
// navigation paid for a fresh monitoring sample and package inventory over SSH
// (several seconds on a remote cloud host). Failures are never cached, so a
// fixed credential takes effect on the next request.
const directProbeTTL = 30 * time.Second

// directProbeTimeout keeps a shared probe alive when the request that started
// it goes away, while still bounding it.
const directProbeTimeout = 45 * time.Second

type probeEntry struct {
	value any
	at    time.Time
	done  chan struct{}
	err   error
}

type probeCache struct {
	mu      sync.Mutex
	entries map[string]*probeEntry
	now     func() time.Time
}

func newProbeCache() *probeCache {
	return &probeCache{entries: map[string]*probeEntry{}, now: time.Now}
}

// get returns a fresh cached value or runs load once for all concurrent callers.
func (c *probeCache) get(ctx context.Context, key string, load func(context.Context) (any, error)) (any, error) {
	c.mu.Lock()
	entry, ok := c.entries[key]
	if ok {
		select {
		case <-entry.done:
			if entry.err == nil && c.now().Sub(entry.at) < directProbeTTL {
				c.mu.Unlock()
				return entry.value, nil
			}
			ok = false
		default:
		}
	}
	if !ok {
		entry = &probeEntry{done: make(chan struct{})}
		c.entries[key] = entry
		c.mu.Unlock()
		go func() {
			probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), directProbeTimeout)
			defer cancel()
			value, err := load(probeCtx)
			c.mu.Lock()
			entry.value, entry.err, entry.at = value, err, c.now()
			if err != nil && c.entries[key] == entry {
				delete(c.entries, key)
			}
			c.mu.Unlock()
			close(entry.done)
		}()
	} else {
		c.mu.Unlock()
	}
	select {
	case <-entry.done:
		return entry.value, entry.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
