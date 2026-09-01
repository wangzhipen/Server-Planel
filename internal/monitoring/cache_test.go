package monitoring

import (
	"testing"
	"time"
)

func TestMetricsCacheExpiresAndSeparatesCurrentFromTrend(t *testing.T) {
	now := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	cache := NewMetricsCache(func() time.Time { return now })
	cache.SetCurrent("summary", []byte(`{"v":1}`))
	if _, ok := cache.GetCurrent("summary"); !ok {
		t.Fatal("current cache miss")
	}
	if _, ok := cache.GetTrend("summary"); ok {
		t.Fatal("current and trend caches must be separate")
	}
	now = now.Add(CurrentCacheTTL + time.Second)
	if _, ok := cache.GetCurrent("summary"); ok {
		t.Fatal("expired current value returned")
	}
}
