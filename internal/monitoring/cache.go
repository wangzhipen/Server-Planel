package monitoring

import (
	"sync"
	"time"
)

const (
	CurrentCacheTTL = 5 * time.Second
	TrendCacheTTL   = 20 * time.Second
)

type cacheItem struct {
	value     []byte
	expiresAt time.Time
}

// MetricsCache is an intentionally small in-process cache. It is not a
// source of truth and does not add Redis or another operational dependency.
type MetricsCache struct {
	mu      sync.RWMutex
	now     func() time.Time
	current map[string]cacheItem
	trend   map[string]cacheItem
}

func NewMetricsCache(now func() time.Time) *MetricsCache {
	if now == nil {
		now = time.Now
	}
	return &MetricsCache{now: now, current: map[string]cacheItem{}, trend: map[string]cacheItem{}}
}

func (c *MetricsCache) GetCurrent(key string) ([]byte, bool) { return c.get(c.current, key) }
func (c *MetricsCache) GetTrend(key string) ([]byte, bool)   { return c.get(c.trend, key) }
func (c *MetricsCache) SetCurrent(key string, value []byte) {
	c.set(c.current, key, value, CurrentCacheTTL)
}
func (c *MetricsCache) SetTrend(key string, value []byte) { c.set(c.trend, key, value, TrendCacheTTL) }
func (c *MetricsCache) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.current = map[string]cacheItem{}
	c.trend = map[string]cacheItem{}
}

func (c *MetricsCache) get(store map[string]cacheItem, key string) ([]byte, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.RLock()
	item, ok := store[key]
	now := c.now()
	c.mu.RUnlock()
	if !ok || !now.Before(item.expiresAt) {
		return nil, false
	}
	return append([]byte(nil), item.value...), true
}

const maxMetricsCacheEntries = 2000

func (c *MetricsCache) set(store map[string]cacheItem, key string, value []byte, ttl time.Duration) {
	if c == nil || key == "" {
		return
	}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(store) >= maxMetricsCacheEntries {
		for k, item := range store {
			if !now.Before(item.expiresAt) {
				delete(store, k)
			}
		}
		if len(store) >= maxMetricsCacheEntries {
			removed := 0
			for k := range store {
				delete(store, k)
				removed++
				if removed >= maxMetricsCacheEntries/4 {
					break
				}
			}
		}
	}
	store[key] = cacheItem{value: append([]byte(nil), value...), expiresAt: now.Add(ttl)}
}
