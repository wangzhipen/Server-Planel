package postgres

import "strings"

// CompatHealthSnapshot summarizes compatdb rewrite and cache efficiency for
// diagnostics and PostgreSQL-native migration burn-down tracking.
type CompatHealthSnapshot struct {
	NativePassthrough uint64  `json:"nativePassthrough"`
	LegacyRewritten   uint64  `json:"legacyRewritten"`
	TotalQueries      uint64  `json:"totalQueries"`
	NativeRatio       float64 `json:"nativeRatio"`
	CacheHits         uint64  `json:"cacheHits"`
	CacheMisses       uint64  `json:"cacheMisses"`
	CacheHitRatio     float64 `json:"cacheHitRatio"`
}

// CompatHealth returns a computed snapshot of compatdb passthrough and cache
// ratios based on live atomic counters.
func CompatHealth() CompatHealthSnapshot {
	stats := CompatStats()
	total := stats.NativePassthrough + stats.LegacyRewritten
	nativeRatio := 1.0
	if total > 0 {
		nativeRatio = float64(stats.NativePassthrough) / float64(total)
	}
	cacheTotal := stats.CacheHits + stats.CacheMisses
	cacheRatio := 0.0
	if cacheTotal > 0 {
		cacheRatio = float64(stats.CacheHits) / float64(cacheTotal)
	}
	return CompatHealthSnapshot{
		NativePassthrough: stats.NativePassthrough,
		LegacyRewritten:   stats.LegacyRewritten,
		TotalQueries:      total,
		NativeRatio:       nativeRatio,
		CacheHits:         stats.CacheHits,
		CacheMisses:       stats.CacheMisses,
		CacheHitRatio:     cacheRatio,
	}
}

// IsNativePGSQL reports whether query passes through compatdb without requiring
// any SQLite-to-PostgreSQL rewrite. Useful in unit tests and migration checks
// when converting repositories to native PostgreSQL SQL.
func IsNativePGSQL(query string) bool {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return true
	}
	return rewriteSQL(trimmed) == trimmed
}
