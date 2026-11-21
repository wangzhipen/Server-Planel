package alerts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

var (
	ErrInvalidRule = errors.New("alert rule is invalid")
	ErrUnavailable = errors.New("alert service unavailable")
)

type HostReader interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

type AccessibleHostReader interface {
	AccessibleHosts(hosts.User) ([]hosts.Host, error)
}

type Service struct {
	Hosts      HostReader
	Store      Repository
	Now        func() time.Time
	Prometheus *monitoring.PrometheusClient
	// OnTransition is told when an alert starts firing or a firing alert
	// resolves (pending alerts that clear are not reported).
	OnTransition func(Instance, State)
	// OnReminder is told when an alert is still firing after 1, 4, 12 and
	// 24 hours and then daily: the reminder's number and how long it fired.
	OnReminder func(Instance, int, time.Duration)
	// OnDigest gets every firing alert once a day (09:00 local) for review.
	OnDigest  func([]Instance)
	reminders reminderState
	// FirstSeen durably records that the engine has seen a host and reports
	// whether this is the first time; that host then gets the baseline rules.
	FirstSeen func(ctx context.Context, hostID string) bool
	baselineState
	usualState
}

func (s *Service) transition(item Instance, state State) {
	if s.OnTransition != nil {
		item.State = state
		go s.OnTransition(item, state)
	}
}

func NewService(hostReader HostReader, store Repository) *Service {
	return &Service{Hosts: hostReader, Store: store, Now: time.Now}
}

func (s *Service) CreateRule(ctx context.Context, user hosts.User, input RuleInput) (Rule, error) {
	if s == nil || s.Hosts == nil || s.Store == nil {
		return Rule{}, ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, strings.TrimSpace(input.HostID))
	if err != nil {
		return Rule{}, hosts.ErrDenied
	}
	if err := validateRule(input); err != nil {
		return Rule{}, err
	}
	now := s.now()
	rule := Rule{ID: "", Name: strings.TrimSpace(input.Name), HostID: host.ID, Metric: input.Metric, Operator: input.Operator, Threshold: input.Threshold, Severity: input.Severity, DurationSeconds: input.DurationSeconds, RecoveryDurationSeconds: input.RecoveryDurationSeconds, CooldownSeconds: input.CooldownSeconds, ChannelID: strings.TrimSpace(input.ChannelID), Enabled: input.Enabled, CreatedAt: now, UpdatedAt: now}
	return s.Store.CreateRule(ctx, rule)
}

func (s *Service) ListRules(ctx context.Context, user hosts.User, hostID string) ([]Rule, error) {
	if s == nil || s.Hosts == nil || s.Store == nil {
		return nil, ErrUnavailable
	}
	if hostID != "" {
		if _, err := s.Hosts.AuthorizeHost(user, hostID); err != nil {
			return nil, hosts.ErrDenied
		}
	}
	if user.Role == "admin" || hostID != "" {
		return s.Store.ListRules(ctx, hostID)
	}
	reader, ok := s.Hosts.(AccessibleHostReader)
	if !ok {
		return nil, hosts.ErrDenied
	}
	visible, err := reader.AccessibleHosts(user)
	if err != nil {
		return nil, err
	}
	items := []Rule{}
	for _, host := range visible {
		rules, err := s.Store.ListRules(ctx, host.ID)
		if err != nil {
			return nil, err
		}
		items = append(items, rules...)
	}
	return items, nil
}

func (s *Service) UpdateRule(ctx context.Context, user hosts.User, id string, input RuleInput) (Rule, error) {
	if s == nil || s.Hosts == nil || s.Store == nil {
		return Rule{}, ErrUnavailable
	}
	rule, err := s.Store.GetRule(ctx, id)
	if err != nil {
		return Rule{}, err
	}
	if _, err := s.Hosts.AuthorizeHost(user, rule.HostID); err != nil {
		return Rule{}, hosts.ErrDenied
	}
	if input.HostID == "" {
		input.HostID = rule.HostID
	}
	if err := validateRule(input); err != nil {
		return Rule{}, err
	}
	if input.HostID != rule.HostID {
		if _, err := s.Hosts.AuthorizeHost(user, input.HostID); err != nil {
			return Rule{}, hosts.ErrDenied
		}
	}
	rule.Name, rule.HostID, rule.Metric, rule.Operator, rule.Threshold, rule.Severity = strings.TrimSpace(input.Name), input.HostID, input.Metric, input.Operator, input.Threshold, input.Severity
	rule.DurationSeconds, rule.RecoveryDurationSeconds, rule.CooldownSeconds, rule.ChannelID, rule.Enabled = input.DurationSeconds, input.RecoveryDurationSeconds, input.CooldownSeconds, strings.TrimSpace(input.ChannelID), input.Enabled
	return s.Store.UpdateRule(ctx, rule)
}

func (s *Service) DeleteRule(ctx context.Context, user hosts.User, id string) error {
	if s == nil || s.Hosts == nil || s.Store == nil {
		return ErrUnavailable
	}
	rule, err := s.Store.GetRule(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.Hosts.AuthorizeHost(user, rule.HostID); err != nil {
		return hosts.ErrDenied
	}
	return s.Store.DeleteRule(ctx, id)
}

func (s *Service) List(ctx context.Context, user hosts.User, filter Filter) ([]Instance, int, error) {
	if s == nil || s.Hosts == nil || s.Store == nil {
		return nil, 0, ErrUnavailable
	}
	if filter.HostID != "" {
		if _, err := s.Hosts.AuthorizeHost(user, filter.HostID); err != nil {
			return nil, 0, hosts.ErrDenied
		}
	} else if user.Role != "admin" {
		reader, ok := s.Hosts.(AccessibleHostReader)
		if !ok {
			return nil, 0, hosts.ErrDenied
		}
		visible, err := reader.AccessibleHosts(user)
		if err != nil {
			return nil, 0, err
		}
		all := []Instance{}
		for _, host := range visible {
			scoped := filter
			scoped.HostID = host.ID
			items, _, err := s.Store.ListInstances(ctx, scoped)
			if err != nil {
				return nil, 0, err
			}
			all = append(all, items...)
		}
		return all, len(all), nil
	}
	return s.Store.ListInstances(ctx, filter)
}

func (s *Service) Detail(ctx context.Context, user hosts.User, id string) (Instance, []Event, error) {
	if s == nil || s.Hosts == nil || s.Store == nil {
		return Instance{}, nil, ErrUnavailable
	}
	item, err := s.Store.GetInstance(ctx, id)
	if err != nil {
		return Instance{}, nil, err
	}
	if _, err := s.Hosts.AuthorizeHost(user, item.HostID); err != nil {
		return Instance{}, nil, hosts.ErrDenied
	}
	events, err := s.Store.Events(ctx, id)
	return item, events, err
}

func (s *Service) Evaluate(ctx context.Context, user hosts.User, hostID string, sample monitoring.Sample) error {
	if s == nil || s.Hosts == nil || s.Store == nil {
		return ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return hosts.ErrDenied
	}
	rules, err := s.Store.ListRules(ctx, host.ID)
	if err != nil {
		return err
	}
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		values := metricValues(rule.Metric, sample)
		if len(values) == 0 {
			continue
		}
		for mount, value := range values {
			if err := s.evaluateRule(ctx, rule, host, mount, value); err != nil {
				return err
			}
		}
		if rule.Metric == "disk_percent" {
			if err := s.resolveVanishedMounts(ctx, rule, host.ID, values); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolveWithoutRule closes alerts whose rule was disabled or deleted: nothing
// evaluates them any more, so they would stay open for good.
func (s *Service) resolveWithoutRule(ctx context.Context) {
	active := map[string]bool{}
	for _, state := range []State{Firing, Pending} {
		items, _, err := s.Store.ListInstances(ctx, Filter{State: string(state), Limit: 200})
		if err != nil {
			continue
		}
		for _, item := range items {
			enabled, seen := active[item.RuleID]
			if !seen {
				rule, err := s.Store.GetRule(ctx, item.RuleID)
				if err != nil && !errors.Is(err, ErrNotFound) {
					continue
				}
				enabled = err == nil && rule.Enabled
				active[item.RuleID] = enabled
			}
			if enabled {
				continue
			}
			now := s.now()
			wasFiring := item.State == Firing
			item.State, item.ResolvedAt, item.ResolvedReason = Resolved, now, "规则已停用或删除 / rule is off or deleted"
			updated, err := s.Store.UpdateInstance(ctx, item)
			if err != nil {
				continue
			}
			if wasFiring {
				s.transition(updated, Resolved)
			}
			_ = s.Store.AppendEvent(ctx, Event{InstanceID: updated.ID, Type: Resolved, Message: updated.ResolvedReason, OccurredAt: now, CreatedAt: now})
		}
	}
}

// resolveVanishedMounts closes a rule's alerts on mounts the host no longer
// reports (an unmounted disk, a removed container's overlay): with no new
// value they could never recover.
func (s *Service) resolveVanishedMounts(ctx context.Context, rule Rule, hostID string, current map[string]float64) error {
	open := []Instance{}
	for _, state := range []State{Firing, Pending} {
		items, _, err := s.Store.ListInstances(ctx, Filter{HostID: hostID, State: string(state), Limit: 500})
		if err != nil {
			return err
		}
		open = append(open, items...)
	}
	now := s.now()
	for _, item := range open {
		if item.RuleID != rule.ID || item.MountPoint == "" || item.State == Resolved {
			continue
		}
		if _, present := current[item.MountPoint]; present {
			continue
		}
		wasFiring := item.State == Firing
		item.State, item.ResolvedAt, item.ResolvedReason = Resolved, now, "挂载点已不存在 / mount point is gone"
		updated, err := s.Store.UpdateInstance(ctx, item)
		if err != nil {
			return err
		}
		if wasFiring {
			s.transition(updated, Resolved)
		}
		if err := s.Store.AppendEvent(ctx, Event{InstanceID: updated.ID, Type: Resolved, Message: updated.ResolvedReason, OccurredAt: now, CreatedAt: now}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) EvaluateAvailability(ctx context.Context, user hosts.User, hostID, metric string, healthy bool) error {
	if s == nil || s.Hosts == nil || s.Store == nil {
		return ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return hosts.ErrDenied
	}
	rules, err := s.Store.ListRules(ctx, host.ID)
	if err != nil {
		return err
	}
	for _, rule := range rules {
		if rule.Enabled && rule.Metric == metric {
			value := 0.0
			if healthy {
				value = 1
			}
			if err := s.evaluateRule(ctx, rule, host, "", value); err != nil {
				return err
			}
		}
	}
	return nil
}

// Start runs the server-side evaluation loop. Browser refreshes only read the
// resulting state; they never drive alert transitions.
func (s *Service) Start(ctx context.Context, collector monitoring.Collector, interval time.Duration) {
	if s == nil || (collector == nil && s.Prometheus == nil) || interval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		s.evaluateAll(ctx, collector)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.evaluateAll(ctx, collector)
			}
		}
	}()
}

func (s *Service) evaluateAll(ctx context.Context, collector monitoring.Collector) {
	reader, ok := s.Hosts.(AccessibleHostReader)
	if !ok {
		return
	}
	s.resolveWithoutRule(ctx)
	visible, err := reader.AccessibleHosts(hosts.User{ID: "alert-engine", Role: "admin"})
	if err != nil {
		return
	}
	for _, host := range visible {
		s.seedBaseline(ctx, host)
		if s.Prometheus != nil {
			// Prometheus is the V1.1 source of truth when configured. A failed
			// query is reported by EvaluatePrometheus instead of silently
			// falling back to a potentially stale Agent sample.
			_ = s.EvaluatePrometheus(ctx, hosts.User{ID: "alert-engine", Role: "admin"}, host.ID, s.Prometheus)
			continue
		}
		if collector == nil {
			continue
		}
		sample, collectErr := collector.Collect(ctx, hosts.User{ID: "alert-engine", Role: "admin"}, host.ID)
		if collectErr != nil {
			_ = s.EvaluateAvailability(ctx, hosts.User{ID: "alert-engine", Role: "admin"}, host.ID, "collection_failed", false)
			if host.ConnectionMode == "agent" {
				_ = s.EvaluateAvailability(ctx, hosts.User{ID: "alert-engine", Role: "admin"}, host.ID, "agent_offline", false)
			}
			continue
		}
		_ = s.Evaluate(ctx, hosts.User{ID: "alert-engine", Role: "admin"}, host.ID, sample)
		if host.ConnectionMode == "agent" {
			healthy := strings.EqualFold(sample.ConnectionStatus, "online")
			_ = s.EvaluateAvailability(ctx, hosts.User{ID: "alert-engine", Role: "admin"}, host.ID, "agent_offline", healthy)
		}
	}
	s.remind(ctx)
}

func (s *Service) evaluateRule(ctx context.Context, rule Rule, host hosts.Host, mount string, value float64) error {
	now := s.now()
	condition := compare(rule.Operator, value, rule.Threshold)
	active, err := s.Store.GetActive(ctx, rule.ID, host.ID, mount)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if errors.Is(err, ErrNotFound) {
		if !condition {
			return nil
		}
		if latest, latestErr := s.Store.LatestResolved(ctx, rule.ID, host.ID, mount); latestErr == nil && rule.CooldownSeconds > 0 && now.Sub(latest.ResolvedAt) < time.Duration(rule.CooldownSeconds)*time.Second {
			return nil
		} else if latestErr != nil && !errors.Is(latestErr, ErrNotFound) {
			return latestErr
		}
		state := Pending
		fired := time.Time{}
		if rule.DurationSeconds <= 0 {
			state, fired = Firing, now
		}
		item := Instance{RuleID: rule.ID, HostID: host.ID, MountPoint: mount, State: state, HostName: host.Name, HostAddress: host.Address, RuleName: rule.Name, Metric: rule.Metric, Operator: rule.Operator, Threshold: rule.Threshold, Severity: rule.Severity, FirstObservedAt: now, FiredAt: fired, LastObservedAt: now, CurrentValue: value, PeakValue: value, CreatedAt: now, UpdatedAt: now}
		created, err := s.Store.CreateInstance(ctx, item)
		if err != nil {
			return err
		}
		if state == Firing {
			s.transition(created, Firing)
		}
		return s.Store.AppendEvent(ctx, Event{InstanceID: created.ID, Type: state, Message: lifecycleMessage(state, rule.Name), OccurredAt: now, CreatedAt: now})
	}
	active.LastObservedAt, active.CurrentValue = now, value
	// A renamed host keeps its open alerts (A-04): they showed the old name
	// for weeks because the name was only copied when the alert began.
	if host.Name != "" {
		active.HostName, active.HostAddress = host.Name, host.Address
	}
	if value > active.PeakValue {
		active.PeakValue = value
	}
	if condition {
		active.NormalObservedAt = time.Time{}
		if active.State == Pending && now.Sub(active.FirstObservedAt) >= time.Duration(rule.DurationSeconds)*time.Second {
			active.State, active.FiredAt = Firing, now
			updated, err := s.Store.UpdateInstance(ctx, active)
			if err != nil {
				return err
			}
			s.transition(updated, Firing)
			return s.Store.AppendEvent(ctx, Event{InstanceID: updated.ID, Type: Firing, Message: lifecycleMessage(Firing, rule.Name), OccurredAt: now, CreatedAt: now})
		}
		_, err := s.Store.UpdateInstance(ctx, active)
		return err
	}
	if active.State == Pending {
		active.State, active.ResolvedAt, active.ResolvedReason = Resolved, now, "条件未持续到触发时长"
		updated, err := s.Store.UpdateInstance(ctx, active)
		if err != nil {
			return err
		}
		return s.Store.AppendEvent(ctx, Event{InstanceID: updated.ID, Type: Resolved, Message: updated.ResolvedReason, OccurredAt: now, CreatedAt: now})
	}
	if active.State == Firing {
		if active.NormalObservedAt.IsZero() {
			active.NormalObservedAt = now
		}
		if rule.RecoveryDurationSeconds <= 0 || now.Sub(active.NormalObservedAt) >= time.Duration(rule.RecoveryDurationSeconds)*time.Second {
			active.State, active.ResolvedAt, active.ResolvedReason = Resolved, now, "指标已恢复正常"
			updated, err := s.Store.UpdateInstance(ctx, active)
			if err != nil {
				return err
			}
			s.transition(updated, Resolved)
			return s.Store.AppendEvent(ctx, Event{InstanceID: updated.ID, Type: Resolved, Message: updated.ResolvedReason, OccurredAt: now, CreatedAt: now})
		}
		_, err := s.Store.UpdateInstance(ctx, active)
		return err
	}
	return nil
}

func validateRule(input RuleInput) error {
	if strings.TrimSpace(input.Name) == "" || len(input.Name) > 160 || strings.TrimSpace(input.HostID) == "" {
		return ErrInvalidRule
	}
	metrics := map[string]bool{"cpu_percent": true, "memory_percent": true, "disk_percent": true, "load_1": true, "failed_services": true, "disk_health_problems": true, "collection_failed": true, "agent_offline": true, "tunnel_disconnected": true}
	if !metrics[input.Metric] {
		return ErrInvalidRule
	}
	if input.Operator == OperatorUnusual {
		// The threshold is how many standard deviations above the week's mean.
		if !usualMetrics[input.Metric] || input.Threshold < 1 || input.Threshold > 10 {
			return ErrInvalidRule
		}
	}
	operators := map[string]bool{">": true, ">=": true, "<": true, "<=": true, "==": true, OperatorUnusual: true}
	if input.Metric == "collection_failed" || input.Metric == "agent_offline" || input.Metric == "tunnel_disconnected" {
		if input.Operator == "" {
			input.Operator = "=="
		}
	}
	if !operators[input.Operator] || input.Threshold < 0 || input.DurationSeconds < 0 || input.RecoveryDurationSeconds < 0 || input.CooldownSeconds < 0 || input.DurationSeconds > 86400 || input.RecoveryDurationSeconds > 86400 || input.CooldownSeconds > 86400 {
		return ErrInvalidRule
	}
	if input.Severity != "warning" && input.Severity != "critical" {
		return ErrInvalidRule
	}
	return nil
}

func metricValues(metric string, sample monitoring.Sample) map[string]float64 {
	switch metric {
	case "cpu_percent":
		return map[string]float64{"": sample.CPU.Usage}
	case "memory_percent":
		return map[string]float64{"": sample.Memory.Usage}
	case "load_1":
		return map[string]float64{"": sample.Load.One}
	case "failed_services":
		return map[string]float64{"": float64(len(sample.FailedServices))}
	case "disk_health_problems":
		values := map[string]float64{}
		for _, disk := range sample.DiskHealth {
			value := 0.0
			if len(disk.Problems()) > 0 {
				value = 1
			}
			values[disk.Device] = value
		}
		return values
	case "disk_percent":
		values := map[string]float64{}
		for _, disk := range monitoring.HostDisks(sample.Disk) {
			values[disk.Mount] = disk.Usage
		}
		return values
	default:
		return nil
	}
}
func compare(operator string, value, threshold float64) bool {
	switch operator {
	case ">":
		return value > threshold
	case ">=":
		return value >= threshold
	case "<":
		return value < threshold
	case "<=":
		return value <= threshold
	case "==":
		return value == threshold
	default:
		return false
	}
}
func lifecycleMessage(state State, rule string) string {
	return fmt.Sprintf("规则 %s 状态变为 %s", rule, state)
}
func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
