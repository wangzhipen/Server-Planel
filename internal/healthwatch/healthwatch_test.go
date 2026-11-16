package healthwatch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func values(numbers ...float64) []Sample {
	out := make([]Sample, len(numbers))
	start := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	for index, number := range numbers {
		out[index] = Sample{At: start.Add(time.Duration(index) * time.Minute), Value: number}
	}
	return out
}

func siteSpec() Spec {
	return Spec{
		Target:  Target{Kind: "site", HostID: "h1", Object: "example.com"},
		Signals: []Signal{ServiceActive("nginx"), ProbeReachable("example.com"), ErrorRatio("example.com"), Restarts("nginx")},
	}
}

func steadySeries() map[string]Series {
	return map[string]Series{
		"active:nginx":      {Baseline: values(1, 1, 1), Observed: values(1, 1)},
		"probe:example.com": {Baseline: values(1, 1, 1), Observed: values(1, 1, 1)},
		"5xx:example.com":   {Baseline: values(0.1, 0.2, 0.1), Observed: values(0.1, 0.1)},
		"restarts:nginx":    {Baseline: values(0, 0, 0), Observed: values(0)},
	}
}

func TestJudge(t *testing.T) {
	cases := []struct {
		name   string
		edit   func(map[string]Series)
		state  State
		reason string
	}{
		{name: "steady", edit: func(map[string]Series) {}, state: Steady, reason: "持平"},
		{name: "hard failure: service stopped", edit: func(s map[string]Series) {
			s["active:nginx"] = Series{Baseline: values(1, 1), Observed: values(1, 0)}
		}, state: Worse, reason: "服务 nginx不再正常"},
		{name: "hard failure: probe failed twice in a row", edit: func(s map[string]Series) {
			s["probe:example.com"] = Series{Baseline: values(1, 1), Observed: values(1, 0, 0)}
		}, state: Worse, reason: "连续 2 次失败"},
		{name: "soft signal worse", edit: func(s map[string]Series) {
			s["5xx:example.com"] = Series{Baseline: values(0.1, 0.1), Observed: values(15, 21)}
		}, state: Worse, reason: "从 0.1% 升到 18%"},
		{name: "restarts above baseline", edit: func(s map[string]Series) {
			s["restarts:nginx"] = Series{Baseline: values(0, 0), Observed: values(2, 2)}
		}, state: Worse, reason: "重启 4 次"},
		{name: "no baseline", edit: func(s map[string]Series) {
			s["5xx:example.com"] = Series{Observed: values(0.1)}
		}, state: Unknown, reason: "改动前没有数据可比"},
		{name: "host offline", edit: func(s map[string]Series) {
			for key := range s {
				s[key] = Series{Err: errors.New("offline")}
			}
		}, state: Unknown, reason: "读不到数据"},
		{name: "noise: one probe miss and a 5xx blip under the floor", edit: func(s map[string]Series) {
			s["probe:example.com"] = Series{Baseline: values(1, 1), Observed: values(1, 0, 1)}
			s["5xx:example.com"] = Series{Baseline: values(0.1, 0.1), Observed: values(0.9, 1.5)}
			s["restarts:nginx"] = Series{Baseline: values(1, 0, 2), Observed: values(1, 1)}
		}, state: Steady},
		{name: "already down before the change", edit: func(s map[string]Series) {
			s["active:nginx"] = Series{Baseline: values(0, 0), Observed: values(0)}
		}, state: Steady},
		{name: "hard failure wins over missing data", edit: func(s map[string]Series) {
			s["active:nginx"] = Series{Baseline: values(1), Observed: values(0)}
			s["5xx:example.com"] = Series{Err: errors.New("no logs")}
		}, state: Worse},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			series := steadySeries()
			tc.edit(series)
			verdict := Judge(siteSpec(), series)
			if verdict.State != tc.state {
				t.Fatalf("state = %s, want %s (%s)", verdict.State, tc.state, verdict.Reason)
			}
			if tc.reason != "" && !strings.Contains(verdict.Reason, tc.reason) {
				t.Fatalf("reason %q does not contain %q", verdict.Reason, tc.reason)
			}
			if verdict.ReasonEN == "" || len(verdict.Signals) != 4 {
				t.Fatalf("verdict incomplete: %+v", verdict)
			}
		})
	}
}

func TestJudgeWithoutSignalsIsUnknown(t *testing.T) {
	if got := Judge(Spec{}, nil).State; got != Unknown {
		t.Fatalf("state = %s", got)
	}
}

func TestObserveReadsBothWindows(t *testing.T) {
	changed := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	var calls [][2]time.Time
	reader := ReaderFunc(func(_ context.Context, _ Target, signal Signal, from, to time.Time) ([]Sample, error) {
		calls = append(calls, [2]time.Time{from, to})
		if to.Equal(changed) {
			return values(0.1), nil
		}
		return values(30), nil
	})
	spec := Spec{Signals: []Signal{ErrorRatio("site")}}
	verdict := Observe(context.Background(), spec, reader, changed, changed.Add(time.Hour))
	if verdict.State != Worse {
		t.Fatalf("state = %s", verdict.State)
	}
	if len(calls) != 2 || !calls[0][0].Equal(changed.Add(-30*time.Minute)) || !calls[1][1].Equal(changed.Add(10*time.Minute)) {
		t.Fatalf("windows = %v", calls)
	}
}
