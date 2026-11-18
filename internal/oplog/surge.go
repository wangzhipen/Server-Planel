package oplog

import (
	"context"
	"time"
)

// ErrorSurge is a source whose errors in one hour are far above the same
// hour on the days before (log audit design 7.2, "compared with itself").
type ErrorSurge struct {
	HostID   string  `json:"hostId"`
	Source   string  `json:"source"`
	Hour     string  `json:"hour"`
	Errors   int64   `json:"errors"`
	Baseline float64 `json:"baseline"`
	// Pattern and Sample are the most frequent error message that hour.
	Pattern string `json:"pattern,omitempty"`
	Sample  string `json:"sample,omitempty"`
}

// ErrorSurges compares the errors each source logged in the hour that
// contains at with the average of the same hour on the 7 days before. A
// source surges when it has at least minimum errors and factor times the
// average (an hour without errors counts as one).
func (s *Store) ErrorSurges(ctx context.Context, at time.Time, factor float64, minimum int64) ([]ErrorSurge, error) {
	at = at.UTC().Truncate(time.Hour)
	current := hourKey(at)
	keys := []any{current}
	for day := 1; day <= 7; day++ {
		keys = append(keys, hourKey(at.AddDate(0, 0, -day)))
	}
	s.mu.Lock()
	if err := s.ensureLocked(ctx); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT host_id, source, hour, SUM(errors) FROM log_segments WHERE hour IN (`+placeholders(len(keys))+`) GROUP BY host_id, source, hour`, keys...)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	type pair struct{ host, source string }
	now, before := map[pair]int64{}, map[pair]int64{}
	for rows.Next() {
		var host, source, hour string
		var errors int64
		if err := rows.Scan(&host, &source, &hour, &errors); err != nil {
			rows.Close()
			s.mu.Unlock()
			return nil, err
		}
		if hour == current {
			now[pair{host, source}] += errors
		} else {
			before[pair{host, source}] += errors
		}
	}
	err = rows.Err()
	rows.Close()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := []ErrorSurge{}
	for key, errors := range now {
		baseline := float64(before[key]) / 7
		if errors < minimum || float64(errors) < factor*max(baseline, 1) {
			continue
		}
		surge := ErrorSurge{HostID: key.host, Source: key.source, Hour: current, Errors: errors, Baseline: baseline}
		clusters, _, _, err := s.Cluster(ctx, Query{Hosts: []string{key.host}, Sources: []string{key.source}, Level: LevelError, From: at, To: at.Add(time.Hour - time.Nanosecond)})
		if err == nil && len(clusters) > 0 {
			surge.Pattern, surge.Sample = clip(clusters[0].Pattern, 300), clip(clusters[0].Sample, 300)
		}
		out = append(out, surge)
	}
	return out, nil
}
