package aitools

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// alert_tuning puts each alert rule next to what its metric actually did on
// each host over the last week (median, p95, peak) and how often the rule
// fired, and suggests a threshold or duration that would stop routine noise
// without hiding real trouble.

func historyValue(metric string, point monitoring.HistoryPoint) (monitoring.Metric, bool) {
	switch metric {
	case "cpu_percent":
		return point.CPU, true
	case "memory_percent":
		return point.Memory, true
	case "disk_percent":
		return point.DiskUsage, true
	case "load_1":
		return point.Load, true
	}
	return monitoring.Metric{}, false
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	index := int(math.Ceil(p*float64(len(sorted)))) - 1
	if index < 0 {
		index = 0
	}
	return sorted[index]
}

func round1(value float64) float64 { return math.Round(value*10) / 10 }

// suggestThreshold proposes a change for a "greater than" rule; it returns
// "" when the rule looks right.
func suggestThreshold(rule alerts.Rule, p95, peak float64, firings int) string {
	if rule.Operator != ">" && rule.Operator != ">=" {
		return ""
	}
	percent := rule.Metric != "load_1"
	switch {
	case firings >= 5 && p95 >= rule.Threshold*0.95:
		next := math.Ceil(p95*1.1/5) * 5
		if percent && next > 98 {
			next = 98
		}
		if next <= rule.Threshold {
			return fmt.Sprintf("7 天触发 %d 次且日常 p95 已接近阈值：建议把持续时间延长到 %d 秒以上，过滤短时尖峰", firings, max(rule.DurationSeconds*2, 300))
		}
		return fmt.Sprintf("7 天触发 %d 次，日常 p95=%.1f 已接近阈值 %.1f：建议阈值调到 %.0f，或持续时间延长到 %d 秒", firings, p95, rule.Threshold, next, max(rule.DurationSeconds*2, 300))
	case firings >= 5:
		return fmt.Sprintf("7 天触发 %d 次但日常值不高，多为短时尖峰：建议持续时间延长到 %d 秒", firings, max(rule.DurationSeconds*2, 300))
	case firings == 0 && peak > 0 && peak < rule.Threshold*0.5 && percent && rule.Threshold > 90:
		return fmt.Sprintf("一周峰值只有 %.1f，阈值 %.0f 偏松，真正出问题时可能来不及：可考虑降到 %.0f", peak, rule.Threshold, math.Max(80, math.Ceil(peak*1.5/5)*5))
	}
	return ""
}

func (d *Deps) alertTuning(ctx context.Context, call ai.LocalCall) (any, error) {
	if d.Alerts == nil || d.Monitor == nil {
		return nil, fmt.Errorf("alerting or metric history is unavailable")
	}
	user := d.user(call)
	hostFilter := arg(call.Arguments, "hostId")
	rules, err := d.Alerts.ListRules(ctx, user, hostFilter)
	if err != nil {
		return nil, err
	}
	visible, err := d.visibleHosts(call)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, host := range visible {
		names[host.ID] = host.Name
	}
	// How often each rule fired on each host in the last week.
	since := time.Now().Add(-7 * 24 * time.Hour)
	firings := map[string]int{}
	instances, _, _ := d.Alerts.List(ctx, user, alerts.Filter{HostID: hostFilter, Limit: 500})
	for _, item := range instances {
		if !item.FiredAt.IsZero() && item.FiredAt.After(since) {
			firings[item.RuleID+"|"+item.HostID]++
		}
	}
	history := map[string][]monitoring.HistoryPoint{}
	pointsFor := func(hostID string) []monitoring.HistoryPoint {
		if points, ok := history[hostID]; ok {
			return points
		}
		points, _ := d.Monitor.History(ctx, hostID, "7d")
		history[hostID] = points
		return points
	}
	rows := []map[string]any{}
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		targets := []string{rule.HostID}
		if rule.HostID == "" {
			targets = nil
			for _, host := range visible {
				if hostFilter == "" || host.ID == hostFilter {
					targets = append(targets, host.ID)
				}
			}
		}
		for _, hostID := range targets {
			row := map[string]any{"rule": rule.Name, "ruleId": rule.ID, "host": names[hostID], "hostId": hostID, "metric": rule.Metric, "condition": fmt.Sprintf("%s %g 持续 %d 秒", rule.Operator, rule.Threshold, rule.DurationSeconds), "severity": rule.Severity, "firings7d": firings[rule.ID+"|"+hostID]}
			var averages, peaks []float64
			for _, point := range pointsFor(hostID) {
				if value, ok := historyValue(rule.Metric, point); ok {
					averages = append(averages, value.Average)
					peaks = append(peaks, value.Maximum)
				}
			}
			if len(averages) == 0 {
				row["note"] = "没有这项指标的一周历史"
				rows = append(rows, row)
				continue
			}
			p95, peak := percentile(averages, 0.95), percentile(peaks, 1)
			row["median"], row["p95"], row["peak"] = round1(percentile(averages, 0.5)), round1(p95), round1(peak)
			if suggestion := suggestThreshold(rule, p95, peak, firings[rule.ID+"|"+hostID]); suggestion != "" {
				row["suggestion"] = suggestion
			}
			rows = append(rows, row)
		}
	}
	out := map[string]any{"rules": rows, "window": "7d"}
	if len(rules) == 0 {
		// No rules yet: give the baseline so sensible first rules can be proposed.
		baselines := []map[string]any{}
		for _, host := range visible {
			if hostFilter != "" && host.ID != hostFilter {
				continue
			}
			entry := map[string]any{"host": host.Name, "hostId": host.ID}
			for _, metric := range []string{"cpu_percent", "memory_percent", "disk_percent", "load_1"} {
				var values []float64
				for _, point := range pointsFor(host.ID) {
					if value, ok := historyValue(metric, point); ok {
						values = append(values, value.Maximum)
					}
				}
				if len(values) > 0 {
					entry[metric] = map[string]float64{"p95": round1(percentile(values, 0.95)), "peak": round1(percentile(values, 1))}
				}
			}
			baselines = append(baselines, entry)
		}
		out["noRules"] = true
		out["baselines"] = baselines
	}
	out["note"] = "Suggestions are starting points: explain them; when the user agrees, apply them with alert_rule_save (several rules in one plan_submit)."
	return out, nil
}

func (d *Deps) tuningTool() ai.LocalTool {
	return ai.LocalTool{
		Name: "alert_tuning", ReadOnly: true,
		Description: "评估告警规则是否合理：把每条规则与对应主机一周内指标的中位数、p95、峰值和规则触发次数放在一起，给出阈值或持续时间的调整建议；没有规则时给出各主机的基线，便于建议初始规则。用户嫌告警太多/太吵、或问阈值该设多少时使用。",
		Parameters:  object(map[string]any{"hostId": str("只看一台主机时填写，可省略")}),
		Run:         d.alertTuning,
	}
}
