package alerts

import (
	"math"
	"sort"
	"time"
)

// Alert fatigue: the metric rules that fired most in a window, how long
// their alerts lasted and how many anyone acknowledged, with a suggested
// change for the noisy ones nobody acts on.

// RuleFatigue is one rule's record over the window.
type RuleFatigue struct {
	RuleID          string  `json:"ruleId"`
	RuleName        string  `json:"ruleName"`
	HostID          string  `json:"hostId,omitempty"`
	Metric          string  `json:"metric"`
	Operator        string  `json:"operator"`
	Severity        string  `json:"severity"`
	Threshold       float64 `json:"threshold"`
	DurationSeconds int     `json:"durationSeconds"`
	// Firings counts alerts that fired; Brief those that cleared within
	// five minutes; Acknowledged those someone acknowledged.
	Firings        int      `json:"firings"`
	Brief          int      `json:"brief"`
	Acknowledged   int      `json:"acknowledged"`
	AverageMinutes float64  `json:"averageMinutes"`
	Hosts          []string `json:"hosts"`
	// Suggestion is set for rules that fire a lot and are rarely acknowledged.
	Suggestion *Suggestion `json:"suggestion,omitempty"`
}

// Suggestion is a new threshold (the metric's P95 of the last days) or a
// longer duration, and how many of the window's alerts it would have avoided.
type Suggestion struct {
	Kind            string  `json:"kind"` // threshold | duration
	Threshold       float64 `json:"threshold"`
	DurationSeconds int     `json:"durationSeconds"`
	P95             float64 `json:"p95,omitempty"`
	Avoided         int     `json:"avoided"`
}

// MinFatigueFirings is how often a rule must fire in the window to be listed.
const MinFatigueFirings = 5

// tunableMetrics are the rules whose metric the panel can read a history of.
var tunableMetrics = map[string]bool{"cpu_percent": true, "memory_percent": true, "load_1": true}

// Tunable says whether a P95 threshold can be suggested for the metric.
func Tunable(metric string) bool { return tunableMetrics[metric] }

// fired lists the alerts of the window that reached the firing state.
func fired(instances []Instance, since time.Time) []Instance {
	out := []Instance{}
	for _, item := range instances {
		if !item.FiredAt.IsZero() && !item.FiredAt.Before(since) {
			out = append(out, item)
		}
	}
	return out
}

// lasted is how long an alert's breach went on, from the first breaching
// sample to the recovery; false while it is still going.
func lasted(item Instance) (time.Duration, bool) {
	if item.ResolvedAt.IsZero() {
		return 0, false
	}
	start := item.FirstObservedAt
	if start.IsZero() {
		start = item.FiredAt
	}
	return item.ResolvedAt.Sub(start), true
}

// Fatigue ranks the rules by firings in the window (at least
// MinFatigueFirings), noisiest first, at most limit of them. acked counts
// acknowledged alerts per rule ID.
func Fatigue(rules []Rule, instances []Instance, acked map[string]int, since time.Time, limit int) []RuleFatigue {
	byRule := map[string][]Instance{}
	for _, item := range fired(instances, since) {
		byRule[item.RuleID] = append(byRule[item.RuleID], item)
	}
	out := []RuleFatigue{}
	for _, rule := range rules {
		items := byRule[rule.ID]
		if len(items) < MinFatigueFirings {
			continue
		}
		record := RuleFatigue{RuleID: rule.ID, RuleName: rule.Name, HostID: rule.HostID, Metric: rule.Metric, Operator: rule.Operator, Severity: rule.Severity, Threshold: rule.Threshold, DurationSeconds: rule.DurationSeconds, Firings: len(items), Acknowledged: acked[rule.ID], Hosts: []string{}}
		hosts := map[string]bool{}
		var total time.Duration
		ended := 0
		for _, item := range items {
			if !hosts[item.HostID] {
				hosts[item.HostID] = true
				record.Hosts = append(record.Hosts, item.HostID)
			}
			if length, ok := lasted(item); ok {
				total += length
				ended++
				if length < 5*time.Minute {
					record.Brief++
				}
			}
		}
		if ended > 0 {
			record.AverageMinutes = math.Round(total.Minutes()/float64(ended)*10) / 10
		}
		if record.Acknowledged > record.Firings {
			record.Acknowledged = record.Firings
		}
		sort.Strings(record.Hosts)
		out = append(out, record)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Firings > out[j].Firings })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// RarelyAcknowledged is the rule the suggestions are for: under a quarter of
// its alerts were acknowledged.
func (f RuleFatigue) RarelyAcknowledged() bool { return f.Acknowledged*4 < f.Firings }

// Suggest proposes a change for a rule that alerts above a threshold: the
// metric's P95 when the threshold sits below it (the rule fires on normal
// load), otherwise a longer duration when most alerts were brief spikes.
// hasP95 is false when no history could be read. Nil means nothing to
// suggest.
func Suggest(f RuleFatigue, instances []Instance, since time.Time, p95 float64, hasP95 bool) *Suggestion {
	if f.Operator != ">" && f.Operator != ">=" {
		return nil
	}
	items := []Instance{}
	for _, item := range fired(instances, since) {
		if item.RuleID == f.RuleID {
			items = append(items, item)
		}
	}
	if hasP95 && Tunable(f.Metric) && p95 >= f.Threshold {
		threshold := math.Ceil(p95)
		if f.Metric == "load_1" {
			threshold = math.Ceil(p95*10) / 10
		}
		if threshold <= f.Threshold {
			threshold = f.Threshold + 1
		}
		if f.Metric != "load_1" && threshold >= 100 {
			// Pinned at the top most of the time: a threshold cannot help.
			return nil
		}
		avoided := 0
		for _, item := range items {
			if item.PeakValue < threshold || (f.Operator == ">" && item.PeakValue == threshold) {
				avoided++
			}
		}
		return &Suggestion{Kind: "threshold", Threshold: threshold, DurationSeconds: f.DurationSeconds, P95: math.Round(p95*10) / 10, Avoided: avoided}
	}
	if f.Brief*2 < f.Firings {
		return nil
	}
	duration := f.DurationSeconds * 2
	if duration < 300 {
		duration = 300
	}
	if duration > 1800 {
		duration = 1800
	}
	if duration <= f.DurationSeconds {
		return nil
	}
	avoided := 0
	for _, item := range items {
		if length, ok := lasted(item); ok && length < time.Duration(duration)*time.Second {
			avoided++
		}
	}
	suggestion := &Suggestion{Kind: "duration", Threshold: f.Threshold, DurationSeconds: duration, Avoided: avoided}
	if hasP95 {
		suggestion.P95 = math.Round(p95*10) / 10
	}
	return suggestion
}

// Percentile is the q-th percentile (0–1) of values, nearest rank.
func Percentile(values []float64, q float64) (float64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	index := int(math.Ceil(q*float64(len(sorted)))) - 1
	if index < 0 {
		index = 0
	}
	return sorted[index], true
}
