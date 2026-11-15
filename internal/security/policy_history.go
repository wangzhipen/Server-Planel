package security

import (
	"context"
	"encoding/json"
)

// Each version a host applied successfully is kept, so the policy page can
// offer to go back to the one before the current (r391 optimisation 11).
// Host state keeps only the latest result, which the history cannot replace.

const historyTimeLayout = "2006-01-02T15:04:05.000000000Z" // fixed width, so text order is time order

func (s *Store) recordPolicyHistory(ctx context.Context, state PolicyHostState) error {
	if state.Status != "applied" || state.Version < 1 {
		return nil
	}
	var count int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_policy_history WHERE host_id=? AND kind=?`, state.HostID, state.Kind).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		// A host that applied a version before the history existed keeps it
		// as its first entry.
		var version int
		var status, applied string
		err := s.DB.QueryRowContext(ctx, `SELECT version,status,applied_at FROM security_policy_hosts WHERE host_id=? AND kind=?`, state.HostID, state.Kind).Scan(&version, &status, &applied)
		if err == nil && status == "applied" && version > 0 && version != state.Version {
			if _, err := s.DB.ExecContext(ctx, `INSERT INTO security_policy_history (host_id,kind,version,applied_at) VALUES (?,?,?,?)`, state.HostID, state.Kind, version, parseTime(applied).UTC().Format(historyTimeLayout)); err != nil {
				return err
			}
		}
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO security_policy_history (host_id,kind,version,applied_at) VALUES (?,?,?,?)`, state.HostID, state.Kind, state.Version, state.AppliedAt.UTC().Format(historyTimeLayout))
	return err
}

// previousPolicyVersion is the newest version the host applied before the
// one it has now, or 0.
func (s *Store) previousPolicyVersion(ctx context.Context, hostID, kind string, current int) int {
	var version int
	if err := s.DB.QueryRowContext(ctx, `SELECT version FROM security_policy_history WHERE host_id=? AND kind=? AND version<>? ORDER BY applied_at DESC LIMIT 1`, hostID, kind, current).Scan(&version); err != nil {
		return 0
	}
	return version
}

// PolicyUnchanged lists the settings of a version that the host already
// has, so a preview can show the whole policy and not only what changes.
func (s *Service) PolicyUnchanged(ctx context.Context, kind, hostID string, version int) []PolicyChange {
	same := []PolicyChange{}
	switch kind {
	case "ssh":
		policy, err := s.sshPolicyVersion(ctx, version)
		raw, _, reportErr := s.Store.Report(ctx, hostID, "ssh")
		if err != nil || reportErr != nil {
			return same
		}
		var report SSHReport
		_ = json.Unmarshal(raw, &report)
		for _, item := range sshDirectiveOrder {
			target := policy.Directives()[item.key]
			if normalizeSSHValue(report.Settings[item.key]) == target {
				same = append(same, PolicyChange{Setting: item.name, Current: target, Target: target})
			}
		}
	case "hardening":
		policy, err := s.hardeningPolicyVersion(ctx, version)
		raw, _, reportErr := s.Store.Report(ctx, hostID, "hardening")
		if err != nil || reportErr != nil {
			return same
		}
		var report HardeningReport
		_ = json.Unmarshal(raw, &report)
		selected := map[string]bool{}
		for _, id := range policy.Items {
			selected[id] = true
		}
		for _, item := range report.Items {
			if selected[item.ID] && item.OK {
				current := firstNonEmpty(item.Current, item.Want)
				same = append(same, PolicyChange{Setting: item.Title + "（" + item.Target + "）", Current: current, Target: current})
			}
		}
	case "firewall":
		policy, err := s.firewallPolicyVersion(ctx, version)
		raw, _, reportErr := s.Store.Report(ctx, hostID, "firewall")
		if err != nil || reportErr != nil {
			return same
		}
		var report FirewallReport
		_ = json.Unmarshal(raw, &report)
		if !report.Managed {
			return same
		}
		for _, rule := range policy.Rules {
			if present, _ := report.hasRule(rule); rule.Enabled && (rule.Action == "allow") == present {
				state := map[bool]string{true: "放行", false: "关闭"}[present]
				same = append(same, PolicyChange{Setting: ruleLabel(rule), Current: state, Target: state})
			}
		}
	}
	return same
}
