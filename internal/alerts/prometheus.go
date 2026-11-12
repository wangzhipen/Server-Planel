package alerts

import (
	"context"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// EvaluatePrometheus evaluates rules from the Prometheus projection. It is
// intentionally opt-in so deployments can migrate from Agent samples without
// changing the durable alert state machine or notification sink.
func (s *Service) EvaluatePrometheus(ctx context.Context, user hosts.User, hostID string, client *monitoring.PrometheusClient) error {
	if s == nil || client == nil || s.Hosts == nil || s.Store == nil {
		return ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, strings.TrimSpace(hostID))
	if err != nil {
		return hosts.ErrDenied
	}
	rules, err := s.Store.ListRules(ctx, host.ID)
	if err != nil {
		return err
	}
	var firstErr error
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		metric, ok := prometheusMetric(rule.Metric)
		if !ok {
			continue
		}
		point, queryErr := client.Query(ctx, metric, host.ID)
		if queryErr != nil {
			// One metric without data (an older Agent, no disks reported)
			// must not stop the host's other rules from being evaluated.
			if firstErr == nil {
				firstErr = fmt.Errorf("query Prometheus metric %s: %w", rule.Metric, queryErr)
			}
			continue
		}
		if rule.Operator == OperatorUnusual {
			threshold, ready := s.usualThreshold(ctx, client, metric, host.ID, rule.Threshold)
			if !ready {
				continue
			}
			rule.Operator, rule.Threshold = ">", threshold
		}
		if err := s.evaluateRule(ctx, rule, host, "", point.Value); err != nil {
			return err
		}
	}
	return firstErr
}

func prometheusMetric(metric string) (monitoring.MetricName, bool) {
	switch metric {
	case "cpu_percent":
		return monitoring.MetricCPU, true
	case "memory_percent":
		return monitoring.MetricMemory, true
	case "load_1":
		return monitoring.MetricLoad, true
	case "disk_percent":
		// The panel projection holds the fullest mount of each host.
		return monitoring.MetricDisk, true
	case "failed_services":
		return monitoring.MetricFailedServices, true
	case "disk_health_problems":
		return monitoring.MetricDiskHealth, true
	case "host_up", "agent_offline":
		return monitoring.MetricHostUp, true
	default:
		return "", false
	}
}
