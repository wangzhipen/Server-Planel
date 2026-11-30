package security

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// Host security states. A host is only "ok" after a check actually ran and
// found nothing open; a host nobody checked is "unchecked", never "safe".
const (
	StateUnchecked   = "unchecked"   // no check has produced a result yet
	StateFailed      = "failed"      // the latest check failed
	StateUnreachable = "unreachable" // the host could not be contacted
	StateOK          = "ok"          // checked, nothing open
	StateWarning     = "warning"     // open medium/low events
	StateRisk        = "risk"        // open high/critical events
)

// HostPosture is the per-host row of the security overview.
type HostPosture struct {
	HostID      string            `json:"hostId"`
	Name        string            `json:"name"`
	OS          string            `json:"os"`
	Group       string            `json:"group"` // the host's environment
	Enabled     bool              `json:"enabled"`
	State       string            `json:"state"`
	Score       *int              `json:"score"` // nil until checked
	Open        int               `json:"open"`
	Severity    map[string]int    `json:"severity"`
	LastChecks  map[string]string `json:"lastChecks"` // tool -> RFC3339
	LastJob     *Job              `json:"lastJob,omitempty"`
	Tools       *ToolStatus       `json:"tools,omitempty"`
	StateReason string            `json:"stateReason,omitempty"`
	Must        int               `json:"must"`
}

func (s *Store) ReportTimes(ctx context.Context) (map[string]map[string]time.Time, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT host_id, tool, created_at FROM security_reports`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]map[string]time.Time{}
	for rows.Next() {
		var hostID, tool, created string
		if err := rows.Scan(&hostID, &tool, &created); err != nil {
			return nil, err
		}
		if result[hostID] == nil {
			result[hostID] = map[string]time.Time{}
		}
		result[hostID][tool] = parseTime(created)
	}
	return result, rows.Err()
}

// Postures computes every managed host's state from stored results, open
// events and the last job; nothing is assumed.
func (s *Service) Postures(ctx context.Context) ([]HostPosture, error) {
	if s.Hosts == nil {
		return []HostPosture{}, nil
	}
	events, err := s.Store.OpenEvents(ctx)
	if err != nil {
		return nil, err
	}
	reports, err := s.Store.ReportTimes(ctx)
	if err != nil {
		return nil, err
	}
	jobs, err := s.Store.Jobs(ctx, "", false, 500)
	if err != nil {
		return nil, err
	}
	lastJob := map[string]Job{}
	for _, job := range jobs { // newest first
		if _, seen := lastJob[job.HostID]; !seen && job.Status != "running" {
			lastJob[job.HostID] = job
		}
	}
	byHost := map[string][]Event{}
	for _, event := range events {
		if event.HostID != "" {
			byHost[event.HostID] = append(byHost[event.HostID], event)
		}
	}
	state := s.state()
	result := []HostPosture{}
	for _, host := range s.Hosts(ctx) {
		posture := HostPosture{HostID: host.ID, Name: host.Name, OS: host.OS, Group: host.Group, Enabled: host.Enabled, Severity: map[string]int{}, LastChecks: map[string]string{}}
		if posture.OS == "" || strings.EqualFold(posture.OS, "unknown") {
			posture.OS = s.collectedOS(ctx, host.ID)
		}
		for tool, at := range reports[host.ID] {
			posture.LastChecks[tool] = at.Format(time.RFC3339)
		}
		state.mu.Lock()
		if tools, ok := state.tools[host.ID]; ok {
			copy := tools
			posture.Tools = &copy
		}
		state.mu.Unlock()
		counts := newTally()
		for _, event := range byHost[host.ID] {
			counts.add(event, s.now())
		}
		posture.Open, posture.Must, posture.Severity = counts.Open, counts.Must, counts.Severity
		checked := len(reports[host.ID]) > 0
		if job, ok := lastJob[host.ID]; ok {
			copy := job
			posture.LastJob = &copy
		}
		switch {
		case !host.Enabled:
			posture.State, posture.StateReason = StateUnchecked, "主机已停用"
		case posture.Tools != nil && posture.Tools.Error != "":
			posture.State, posture.StateReason = StateUnreachable, posture.Tools.Error
		case posture.LastJob != nil && posture.LastJob.Status == "failed" && !reportAfter(reports[host.ID], posture.LastJob.StartedAt):
			posture.State, posture.StateReason = StateFailed, posture.LastJob.Error
		case posture.Must > 0:
			posture.State = StateRisk
		case posture.Open > 0:
			posture.State = StateWarning
		case checked:
			posture.State = StateOK
		default:
			posture.State, posture.StateReason = StateUnchecked, "尚未运行任何检测"
		}
		if checked || posture.Open > 0 {
			value := counts.rounded()
			posture.Score = &value
		}
		result = append(result, posture)
	}
	order := map[string]int{StateRisk: 0, StateFailed: 1, StateUnreachable: 2, StateWarning: 3, StateUnchecked: 4, StateOK: 5}
	sort.SliceStable(result, func(i, j int) bool { return order[result[i].State] < order[result[j].State] })
	return result, nil
}

func reportAfter(reports map[string]time.Time, at time.Time) bool {
	for _, created := range reports {
		if created.After(at) {
			return true
		}
	}
	return false
}

// collectedOS names the host's system from the last vulnerability check
// when the inventory does not know it.
func (s *Service) collectedOS(ctx context.Context, hostID string) string {
	raw, _, err := s.Store.Report(ctx, hostID, "vuln")
	if err != nil {
		return ""
	}
	var report struct {
		OS string `json:"os"`
	}
	_ = json.Unmarshal(raw, &report)
	return report.OS
}
