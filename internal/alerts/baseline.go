package alerts

import (
	"context"
	"sync"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// baselineRules are the rules every host gets once, so a new host is watched
// for a filling disk (every mount, Windows drives included), memory
// exhaustion, unusual load and a lost Agent without anyone writing rules first.
// diskHealthRule fires as soon as a disk's SMART report shows the signs that
// come before a failure; those do not go away by waiting.
var diskHealthRule = RuleInput{Name: "磁盘健康（SMART）有问题", Metric: "disk_health_problems", Operator: ">=", Threshold: 1, Severity: "critical", DurationSeconds: 0, RecoveryDurationSeconds: 3600, CooldownSeconds: 86400}

func baselineRules(host hosts.Host) []RuleInput {
	rules := []RuleInput{
		{Name: "磁盘使用率超过 85%", Metric: "disk_percent", Operator: ">=", Threshold: 85, Severity: "warning", DurationSeconds: 300, RecoveryDurationSeconds: 300, CooldownSeconds: 3600},
		{Name: "磁盘使用率超过 95%", Metric: "disk_percent", Operator: ">=", Threshold: 95, Severity: "critical", DurationSeconds: 120, RecoveryDurationSeconds: 300, CooldownSeconds: 1800},
		{Name: "内存使用率超过 95%", Metric: "memory_percent", Operator: ">=", Threshold: 95, Severity: "warning", DurationSeconds: 600, RecoveryDurationSeconds: 300, CooldownSeconds: 3600},
		// Load depends on the core count, so the line is each host's own: the
		// past week's usual load plus three standard deviations, for 15 minutes.
		{Name: "负载明显高于平时", Metric: "load_1", Operator: OperatorUnusual, Threshold: 3, Severity: "warning", DurationSeconds: 900, RecoveryDurationSeconds: 600, CooldownSeconds: 7200},
	}
	if host.ConnectionMode == "agent" {
		rules = append(rules, RuleInput{Name: "有服务失败或反复重启", Metric: "failed_services", Operator: ">=", Threshold: 1, Severity: "warning", DurationSeconds: 600, RecoveryDurationSeconds: 300, CooldownSeconds: 21600})
		rules = append(rules, diskHealthRule)
		rules = append(rules, RuleInput{Name: "Agent 离线", Metric: "agent_offline", Operator: "<", Threshold: 1, Severity: "critical", DurationSeconds: 180, RecoveryDurationSeconds: 60, CooldownSeconds: 1800})
	}
	for index := range rules {
		rules[index].HostID, rules[index].Enabled = host.ID, true
	}
	return rules
}

// seedBaseline gives a host the baseline rules the first time the engine sees
// it. FirstSeen records that durably, so rules a user deletes stay deleted;
// a host that already has rules of its own is left as it is.
func (s *Service) seedBaseline(ctx context.Context, host hosts.Host) {
	if s.FirstSeen == nil {
		return
	}
	s.baselineMu.Lock()
	if s.baselineDone == nil {
		s.baselineDone = map[string]bool{}
	}
	done := s.baselineDone[host.ID]
	s.baselineDone[host.ID] = true
	s.baselineMu.Unlock()
	if done {
		return
	}
	first := s.FirstSeen(ctx, host.ID)
	// The disk health rule came later: every host records it, and a host
	// seeded before it existed gets it now, unless it has one already.
	diskHealthNew := host.ConnectionMode == "agent" && s.FirstSeen(ctx, host.ID+".disk_health")
	if !first {
		if diskHealthNew && !s.hasRule(ctx, host.ID, diskHealthRule.Metric) {
			input := diskHealthRule
			input.HostID, input.Enabled = host.ID, true
			_, _ = s.CreateRule(ctx, hosts.User{ID: "alert-engine", Role: "admin"}, input)
		}
		return
	}
	if existing, err := s.Store.ListRules(ctx, host.ID); err != nil || len(existing) > 0 {
		return
	}
	for _, input := range baselineRules(host) {
		_, _ = s.CreateRule(ctx, hosts.User{ID: "alert-engine", Role: "admin"}, input)
	}
}

type baselineState struct {
	baselineMu   sync.Mutex
	baselineDone map[string]bool
}

func (s *Service) hasRule(ctx context.Context, hostID, metric string) bool {
	existing, err := s.Store.ListRules(ctx, hostID)
	if err != nil {
		return true
	}
	for _, rule := range existing {
		if rule.Metric == metric {
			return true
		}
	}
	return false
}
