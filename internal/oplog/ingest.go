package oplog

import (
	"context"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/logship"
)

var levels = map[string]bool{LevelDebug: true, LevelInfo: true, LevelWarning: true, LevelError: true}

// Ingest stores one batch from an Agent and returns, per source, the highest
// sequence stored, plus the sources the host should ship from now on. Lines
// of sources the panel no longer wants are acknowledged and dropped.
func (s *Store) Ingest(ctx context.Context, hostID string, states []protocol.LogSourceState, events []protocol.LogEvent) (map[string]int64, []protocol.OpsLogSource, error) {
	if hostID == "" || len(events) > maxBatch || len(states) > 2*logship.MaxOpsSources {
		return nil, nil, ErrInvalid
	}
	accepted, collect, records, shipped, err := s.ingest(ctx, hostID, states, events)
	if err == nil && s.Access != nil && len(records) > 0 {
		s.Access(hostID, records)
	}
	if err == nil && s.Shipped != nil && len(shipped) > 0 {
		s.Shipped(hostID, shipped)
	}
	return accepted, collect, err
}

// ShippedLine is a stored line as the export to SIEMs sees it (LA5).
type ShippedLine struct {
	Source  string
	Seq     int64
	At      time.Time
	Level   string
	Message string
}

func (s *Store) ingest(ctx context.Context, hostID string, states []protocol.LogSourceState, events []protocol.LogEvent) (map[string]int64, []protocol.OpsLogSource, []AccessRecord, []ShippedLine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return nil, nil, nil, nil, err
	}
	list, err := s.sourcesLocked(ctx, hostID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	var shipped []ShippedLine
	now := s.now()
	known := map[string]*Source{}
	collect := make([]protocol.OpsLogSource, 0, len(list))
	for index := range list {
		if PanelKind(list[index].Kind) {
			// Written by the panel: an Agent can neither collect nor
			// ship into it.
			continue
		}
		known[list[index].Name()] = &list[index]
		collect = append(collect, protocol.OpsLogSource{Kind: list[index].Kind, Target: list[index].Target})
	}
	changed := map[string]bool{}
	for _, state := range states {
		item := known[state.Source]
		if item == nil {
			continue
		}
		if epoch := strings.TrimSpace(state.Epoch); epoch != "" && epoch != item.Epoch {
			// A new Agent state (reinstall, lost state file) numbers from
			// one again; that is not a gap.
			item.Epoch, item.LastSeq = epoch, 0
		}
		item.Mode, item.Error = clip(state.Mode, 200), clip(audit.Redact(state.Error), 500)
		item.Dropped, item.BufferBytes = max(state.Dropped, 0), max(state.BufferBytes, 0)
		changed[state.Source] = true
	}
	accepted := map[string]int64{}
	bySource := map[string][]storedLine{}
	order := []string{}
	attacks := attackBatch{}
	records := []AccessRecord{}
	for _, event := range events {
		item := known[event.Source]
		if item == nil {
			if event.Seq > accepted[event.Source] {
				accepted[event.Source] = event.Seq
			}
			continue
		}
		if event.Seq <= item.LastSeq {
			continue // already stored
		}
		if item.LastSeq > 0 && event.Seq > item.LastSeq+1 {
			item.Gaps += event.Seq - item.LastSeq - 1
		}
		item.LastSeq = event.Seq
		at := parseStamp(event.Time)
		if at.IsZero() || at.After(now.Add(time.Hour)) {
			at = now
		}
		level := event.Severity
		if !levels[level] {
			level = LevelInfo
		}
		message := clip(audit.Redact(strings.ToValidUTF8(event.Message, "?")), maxMessage)
		if _, seen := bySource[event.Source]; !seen {
			order = append(order, event.Source)
		}
		bySource[event.Source] = append(bySource[event.Source], storedLine{Seq: event.Seq, At: stamp(at), Level: level, Message: message})
		if s.Shipped != nil {
			shipped = append(shipped, ShippedLine{Source: event.Source, Seq: event.Seq, At: at, Level: level, Message: message})
		}
		if at.After(item.LastAt) {
			item.LastAt = at
		}
		item.Lines++
		changed[event.Source] = true
		if item.Kind == logship.OpsAccess {
			if record, ok := attacks.add(hostID, message, at); ok {
				records = append(records, record)
			}
		}
	}
	for _, name := range order {
		if err := s.appendLocked(ctx, hostID, name, bySource[name], now); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	for name := range changed {
		if err := s.saveSourceLocked(ctx, *known[name]); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	for name, item := range known {
		accepted[name] = item.LastSeq
	}
	if err := s.saveAttacksLocked(ctx, attacks); err != nil {
		return nil, nil, nil, nil, err
	}
	return accepted, collect, records, shipped, nil
}

func clip(text string, limit int) string {
	if len(text) > limit {
		return strings.ToValidUTF8(text[:limit], "")
	}
	return text
}
