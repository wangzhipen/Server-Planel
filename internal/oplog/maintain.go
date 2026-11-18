package oplog

import (
	"context"
	"log"
	"time"
)

// attackDays is how long the per-day attack counts are kept.
const attackDays = 90

// MaintainResult says what one maintenance pass did.
type MaintainResult struct {
	Closed  int   `json:"closed"`
	Expired int   `json:"expired"`
	Evicted int   `json:"evicted"`
	Freed   int64 `json:"freed"`
}

// Maintain closes finished segments, deletes those past the retention and,
// when the logs reach 90% of their cap, the oldest until they are under 80%.
func (s *Store) Maintain(ctx context.Context) (MaintainResult, error) {
	out := MaintainResult{}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return out, err
	}
	now := s.now()
	// Hours that ended, and segments left open by a previous run.
	for key, current := range s.open {
		if current.row.Hour != hourKey(now) {
			s.closeLocked(ctx, key)
			out.Closed++
		}
	}
	segments, err := s.segmentsLocked(ctx, segmentFilter{})
	if err != nil {
		return out, err
	}
	for _, row := range segments {
		if row.Closed {
			continue
		}
		if current := s.open[row.HostID+"|"+row.Source]; current != nil && current.row.ID == row.ID {
			continue
		}
		if err := s.compress(&row); err != nil {
			log.Printf("operational logs: closing %s: %v", row.File, err)
		}
		row.Closed = true
		if err := s.updateSegmentLocked(ctx, row); err != nil {
			return out, err
		}
		out.Closed++
	}
	settings, err := s.settingsLocked(ctx)
	if err != nil {
		return out, err
	}
	cutoff := now.AddDate(0, 0, -settings.RetentionDays)
	segments, err = s.segmentsLocked(ctx, segmentFilter{})
	if err != nil {
		return out, err
	}
	kept := segments[:0]
	for _, row := range segments {
		if row.Closed && row.ToAt.Before(cutoff) && !s.held(row) && (s.Keep == nil || !s.Keep(row)) {
			if err := s.removeSegmentLocked(ctx, row); err != nil {
				return out, err
			}
			out.Expired++
			out.Freed += row.DiskBytes
			continue
		}
		kept = append(kept, row)
	}
	usage, err := s.usageLocked(ctx)
	if err != nil {
		return out, err
	}
	if usage.CapBytes > 0 && usage.Bytes >= usage.CapBytes*9/10 {
		used := usage.Bytes
		for _, row := range kept { // oldest first
			if used < usage.CapBytes*8/10 {
				break
			}
			if !row.Closed || s.held(row) {
				continue
			}
			if err := s.removeSegmentLocked(ctx, row); err != nil {
				return out, err
			}
			used -= row.DiskBytes
			out.Evicted++
			out.Freed += row.DiskBytes
		}
		if out.Evicted > 0 {
			log.Printf("operational logs reached %d of %d bytes: removed the %d oldest segments", usage.Bytes, usage.CapBytes, out.Evicted)
		}
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM log_attack_stats WHERE day < ?`, now.AddDate(0, 0, -attackDays).Format("2006-01-02")); err != nil {
		return out, err
	}
	return out, nil
}

// Close closes every open segment (on shutdown).
func (s *Store) Close(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key := range s.open {
		s.closeLocked(ctx, key)
	}
}

// Run maintains the store every five minutes until ctx ends.
func (s *Store) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		if _, err := s.Maintain(ctx); err != nil && ctx.Err() == nil {
			log.Printf("operational logs maintenance: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
