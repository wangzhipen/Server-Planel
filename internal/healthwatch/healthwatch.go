// Package healthwatch judges whether something got worse after a change by
// comparing it with itself just before the change (design F1). Trials (F2),
// rollouts and the "verifying" step of automatic fixes all ask it, so the
// same numbers always give the same answer.
//
// Rules, chosen so noise does not trigger a revert:
//   - a hard signal (service running, probe reachable, ready replicas) is
//     worse as soon as it is down for its run of samples — unless it was
//     already down before the change;
//   - a soft signal (error ratio, restarts, slow queries) is worse only when
//     it is both well above its own baseline and above an absolute floor;
//   - a signal with no data cannot be judged: unknown, never a revert.
package healthwatch

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// State is the outcome of a judgement.
type State string

const (
	Steady  State = "steady"
	Worse   State = "worse"
	Unknown State = "unknown"
)

// Rule says how a signal is judged.
type Rule string

const (
	// RuleUp: values are 1 (up) or 0 (down); worse when the last Run
	// observed samples are all down. Ready replicas use it too (0 is down).
	RuleUp Rule = "up"
	// RuleRatio: worse when the observed mean is above baseline×Factor and
	// above Floor (e.g. 5xx share: ×3 and 2 %).
	RuleRatio Rule = "ratio"
	// RuleCount: events counted in the window (restarts, slow queries);
	// worse when the observed count is more than Floor above the baseline's
	// count scaled to the same length.
	RuleCount Rule = "count"
)

// Default windows: 30 minutes before the change, 10 minutes after it.
const (
	DefaultBaseline = 30 * time.Minute
	DefaultWindow   = 10 * time.Minute
)

// Target is what is watched.
type Target struct {
	Kind      string `json:"kind"` // host, service, site, database, workload
	HostID    string `json:"hostId,omitempty"`
	ClusterID string `json:"clusterId,omitempty"`
	Object    string `json:"object,omitempty"`
}

// Signal is one thing to look at.
type Signal struct {
	Name  string    `json:"name"`
	Label [2]string `json:"label"` // words for the reason, Chinese then English
	Rule  Rule      `json:"rule"`
	// Hard signals need no baseline; soft ones do.
	Factor float64 `json:"factor,omitempty"`
	Floor  float64 `json:"floor,omitempty"`
	// Run is how many down samples in a row make RuleUp worse (default 1).
	Run int `json:"run,omitempty"`
	// Unit is appended to numbers in the reason ("%" for ratios).
	Unit string `json:"unit,omitempty"`
}

// Hard reports whether the signal is judged without a baseline.
func (s Signal) Hard() bool { return s.Rule == RuleUp }

// Spec is what a change asks to be watched.
type Spec struct {
	Target   Target        `json:"target"`
	Baseline time.Duration `json:"baseline"`
	Window   time.Duration `json:"window"`
	Signals  []Signal      `json:"signals"`
}

func (s Spec) windows() (time.Duration, time.Duration) {
	baseline, window := s.Baseline, s.Window
	if baseline <= 0 {
		baseline = DefaultBaseline
	}
	if window <= 0 {
		window = DefaultWindow
	}
	return baseline, window
}

// Common signals, so every caller words and weighs them the same way.
func ServiceActive(unit string) Signal {
	return Signal{Name: "active:" + unit, Label: [2]string{"服务 " + unit, "service " + unit}, Rule: RuleUp, Run: 1}
}

func ProbeReachable(name string) Signal {
	return Signal{Name: "probe:" + name, Label: [2]string{"拨测 " + name, "probe " + name}, Rule: RuleUp, Run: 2}
}

func ReadyReplicas(workload string) Signal {
	return Signal{Name: "ready:" + workload, Label: [2]string{workload + " 就绪副本", workload + " ready replicas"}, Rule: RuleUp, Run: 1}
}

func ErrorRatio(name string) Signal {
	return Signal{Name: "5xx:" + name, Label: [2]string{name + " 的 5xx 比例", name + " 5xx share"}, Rule: RuleRatio, Factor: 3, Floor: 2, Unit: "%"}
}

func Restarts(name string) Signal {
	return Signal{Name: "restarts:" + name, Label: [2]string{name + " 重启", name + " restarts"}, Rule: RuleCount, Floor: 2}
}

func SlowQueries(name string) Signal {
	return Signal{Name: "slow:" + name, Label: [2]string{name + " 慢查询", name + " slow queries"}, Rule: RuleCount, Floor: 5}
}

// Sample is one reading.
type Sample struct {
	At    time.Time `json:"at"`
	Value float64   `json:"value"`
}

// Series are the readings of one signal before and after the change.
type Series struct {
	Baseline []Sample
	Observed []Sample
	// Err is set when the readings could not be fetched (host offline).
	Err error
}

// SignalResult is the judgement of one signal.
type SignalResult struct {
	Name     string  `json:"name"`
	State    State   `json:"state"`
	Hard     bool    `json:"hard"`
	Baseline float64 `json:"baseline"`
	Observed float64 `json:"observed"`
	Reason   string  `json:"reason"`
	ReasonEN string  `json:"reasonEn"`
}

// Verdict is the judgement of a whole spec.
type Verdict struct {
	State    State          `json:"state"`
	Signals  []SignalResult `json:"signals"`
	Reason   string         `json:"reason"`
	ReasonEN string         `json:"reasonEn"`
}

// Judge decides from readings already in hand. Missing series count as no
// data.
func Judge(spec Spec, series map[string]Series) Verdict {
	baselineLength, window := spec.windows()
	verdict := Verdict{State: Steady, Signals: []SignalResult{}}
	if len(spec.Signals) == 0 {
		verdict.State = Unknown
		verdict.Reason, verdict.ReasonEN = "没有可观察的信号，未自动处理", "Nothing to watch, so nothing was done automatically"
		return verdict
	}
	for _, signal := range spec.Signals {
		result := judgeSignal(signal, series[signal.Name], window, baselineLength)
		verdict.Signals = append(verdict.Signals, result)
	}
	worse, unknown := []SignalResult{}, []SignalResult{}
	for _, result := range verdict.Signals {
		switch result.State {
		case Worse:
			worse = append(worse, result)
		case Unknown:
			unknown = append(unknown, result)
		}
	}
	minutes := strconv.Itoa(int(math.Round(window.Minutes())))
	switch {
	case len(worse) > 0:
		verdict.State = Worse
		verdict.Reason = "改动后" + joinReasons(worse, false, "，")
		verdict.ReasonEN = "After the change, " + joinReasons(worse, true, "; ")
	case len(unknown) > 0:
		verdict.State = Unknown
		verdict.Reason = "数据不足，未自动处理：" + joinReasons(unknown, false, "，")
		verdict.ReasonEN = "Not enough data, so nothing was done automatically: " + joinReasons(unknown, true, "; ")
	default:
		verdict.Reason = "观察 " + minutes + " 分钟，各项与改动前持平"
		verdict.ReasonEN = "Watched for " + minutes + " minutes; everything is as it was before the change"
	}
	return verdict
}

func joinReasons(results []SignalResult, english bool, separator string) string {
	parts := make([]string, 0, len(results))
	for _, result := range results {
		if english {
			parts = append(parts, result.ReasonEN)
		} else {
			parts = append(parts, result.Reason)
		}
	}
	return strings.Join(parts, separator)
}

func judgeSignal(signal Signal, series Series, window, baselineLength time.Duration) SignalResult {
	result := SignalResult{Name: signal.Name, State: Steady, Hard: signal.Hard()}
	zh, en := signal.Label[0], signal.Label[1]
	if zh == "" {
		zh = signal.Name
	}
	if en == "" {
		en = signal.Name
	}
	noData := func(what, whatEN string) SignalResult {
		result.State = Unknown
		result.Reason = zh + what
		result.ReasonEN = en + whatEN
		return result
	}
	if series.Err != nil {
		return noData("读不到数据", " could not be read")
	}
	if len(series.Observed) == 0 {
		return noData("改动后没有数据", " has no data since the change")
	}
	switch signal.Rule {
	case RuleUp:
		run := signal.Run
		if run < 1 {
			run = 1
		}
		result.Observed = series.Observed[len(series.Observed)-1].Value
		result.Baseline = mean(series.Baseline)
		down := trailingDown(series.Observed)
		if down < run {
			return result
		}
		// Down before the change too: not this change's doing.
		if len(series.Baseline) > 0 && allDown(series.Baseline) {
			result.Reason, result.ReasonEN = zh+"改动前已经异常", en+" was already down before the change"
			return result
		}
		result.State = Worse
		if run > 1 {
			result.Reason = fmt.Sprintf("%s连续 %d 次失败", zh, down)
			result.ReasonEN = fmt.Sprintf("%s failed %d times in a row", en, down)
		} else {
			result.Reason, result.ReasonEN = zh+"不再正常", en+" is down"
		}
		return result
	case RuleRatio:
		if len(series.Baseline) == 0 {
			return noData("改动前没有数据可比", " has no data from before the change to compare with")
		}
		result.Baseline, result.Observed = mean(series.Baseline), mean(series.Observed)
		factor := signal.Factor
		if factor <= 0 {
			factor = 3
		}
		if result.Observed > result.Baseline*factor && result.Observed > signal.Floor {
			result.State = Worse
			result.Reason = fmt.Sprintf("%s从 %s 升到 %s", zh, number(result.Baseline, signal.Unit), number(result.Observed, signal.Unit))
			result.ReasonEN = fmt.Sprintf("%s rose from %s to %s", en, number(result.Baseline, signal.Unit), number(result.Observed, signal.Unit))
		}
		return result
	case RuleCount:
		if len(series.Baseline) == 0 {
			return noData("改动前没有数据可比", " has no data from before the change to compare with")
		}
		scale := 1.0
		if baselineLength > 0 {
			scale = float64(window) / float64(baselineLength)
		}
		result.Baseline, result.Observed = sum(series.Baseline)*scale, sum(series.Observed)
		if result.Observed-result.Baseline > signal.Floor {
			result.State = Worse
			result.Reason = fmt.Sprintf("%s %s 次（之前同样时长约 %s 次）", zh, number(result.Observed, ""), number(result.Baseline, ""))
			result.ReasonEN = fmt.Sprintf("%s: %s (about %s in the same time before)", en, number(result.Observed, ""), number(result.Baseline, ""))
		}
		return result
	}
	return noData("的判断方式未知", " has an unknown rule")
}

func trailingDown(samples []Sample) int {
	count := 0
	for index := len(samples) - 1; index >= 0 && samples[index].Value <= 0; index-- {
		count++
	}
	return count
}

func allDown(samples []Sample) bool {
	for _, sample := range samples {
		if sample.Value > 0 {
			return false
		}
	}
	return true
}

func mean(samples []Sample) float64 {
	if len(samples) == 0 {
		return 0
	}
	return sum(samples) / float64(len(samples))
}

func sum(samples []Sample) float64 {
	total := 0.0
	for _, sample := range samples {
		total += sample.Value
	}
	return total
}

func number(value float64, unit string) string {
	text := strconv.FormatFloat(value, 'f', 1, 64)
	text = strings.TrimSuffix(text, ".0")
	return text + unit
}

// Reader fetches the readings of one signal between from and to.
type Reader interface {
	Read(ctx context.Context, target Target, signal Signal, from, to time.Time) ([]Sample, error)
}

// ReaderFunc adapts a function to Reader.
type ReaderFunc func(ctx context.Context, target Target, signal Signal, from, to time.Time) ([]Sample, error)

func (f ReaderFunc) Read(ctx context.Context, target Target, signal Signal, from, to time.Time) ([]Sample, error) {
	return f(ctx, target, signal, from, to)
}

// Observe reads every signal around changedAt and judges them. The window
// runs from changedAt to now (at most the spec's window).
func Observe(ctx context.Context, spec Spec, reader Reader, changedAt, now time.Time) Verdict {
	baselineLength, window := spec.windows()
	end := changedAt.Add(window)
	if now.Before(end) {
		end = now
	}
	series := map[string]Series{}
	for _, signal := range spec.Signals {
		if reader == nil {
			series[signal.Name] = Series{Err: fmt.Errorf("no reader")}
			continue
		}
		var entry Series
		before, err := reader.Read(ctx, spec.Target, signal, changedAt.Add(-baselineLength), changedAt)
		if err != nil {
			entry.Err = err
		}
		after, err := reader.Read(ctx, spec.Target, signal, changedAt, end)
		if err != nil {
			entry.Err = err
		}
		entry.Baseline, entry.Observed = before, after
		series[signal.Name] = entry
	}
	return Judge(spec, series)
}
