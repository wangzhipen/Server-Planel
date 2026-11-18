package oplog

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

// KindK8sEvents is a source the panel writes itself: a cluster's Warning
// events (log audit LA6), stored under the cluster's first server host so
// they are searched next to that host's logs. Target is the cluster ID.
const KindK8sEvents = "k8s-events"

// PanelKind reports whether kind is written by the panel, not an Agent.
// Such sources are never sent to Agents and a sources update keeps them.
func PanelKind(kind string) bool { return kind == KindK8sEvents }

// PanelLine is one line the panel writes.
type PanelLine struct {
	At      time.Time
	Level   string
	Message string
}

// AppendPanel stores lines of a panel source, creating it on first use.
// Lines not newer than the source's last line are skipped, so a caller may
// hand over the same window again.
func (s *Store) AppendPanel(ctx context.Context, hostID, kind, target string, lines []PanelLine) (int, error) {
	if s == nil || hostID == "" || !PanelKind(kind) || target == "" {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return 0, err
	}
	list, err := s.sourcesLocked(ctx, hostID)
	if err != nil {
		return 0, err
	}
	now := s.now()
	name := kind + ":" + target
	var item *Source
	for index := range list {
		if list[index].Name() == name {
			item = &list[index]
		}
	}
	if item == nil {
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO log_ops_sources (host_id, source, kind, target, created_at) VALUES (?, ?, ?, ?, ?)`, hostID, name, kind, target, stamp(now)); err != nil {
			return 0, err
		}
		item = &Source{HostID: hostID, Kind: kind, Target: target, CreatedAt: now}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].At.Before(lines[j].At) })
	stored := []storedLine{}
	cutoff := item.LastAt
	for _, line := range lines {
		at := line.At
		if at.IsZero() || at.After(now.Add(time.Hour)) {
			at = now
		}
		if !at.After(cutoff) {
			continue
		}
		level := line.Level
		if !levels[level] {
			level = LevelInfo
		}
		item.LastSeq++
		if at.After(item.LastAt) {
			item.LastAt = at
		}
		item.Lines++
		stored = append(stored, storedLine{Seq: item.LastSeq, At: stamp(at), Level: level, Message: clip(audit.Redact(strings.ToValidUTF8(line.Message, "?")), maxMessage)})
	}
	item.Mode = "panel"
	if len(stored) == 0 {
		return 0, nil
	}
	if err := s.appendLocked(ctx, hostID, name, stored, now); err != nil {
		return 0, err
	}
	return len(stored), s.saveSourceLocked(ctx, *item)
}
