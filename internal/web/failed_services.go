package web

import (
	"context"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

// ignoredFailures caches the per-host ignored failed services for the
// Agent metric pushes, which arrive every few seconds.
var ignoredFailures = &ignoredFailureCache{}

type ignoredFailureCache struct {
	mu    sync.Mutex
	value map[string][]string
	at    time.Time
}

func (c *ignoredFailureCache) of(ctx context.Context, store *settings.Service, hostID string) []string {
	if store == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.value == nil || time.Since(c.at) > time.Minute {
		value, err := store.IgnoredFailedServices(ctx)
		if err != nil && c.value != nil {
			return c.value[hostID]
		}
		c.value, c.at = value, time.Now()
	}
	return c.value[hostID]
}

func (c *ignoredFailureCache) forget() {
	c.mu.Lock()
	c.value = nil
	c.mu.Unlock()
}
