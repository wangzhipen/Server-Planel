package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/autoupdate"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

type beatStore map[string]string

func (m beatStore) GetJSON(_ context.Context, key string, target any) (bool, error) {
	value, ok := m[key]
	if ok {
		return true, json.Unmarshal([]byte(value), target)
	}
	return false, nil
}

func (m beatStore) SetJSON(_ context.Context, key string, value any) error {
	data, err := json.Marshal(value)
	m[key] = string(data)
	return err
}

func TestPanelBeat(t *testing.T) {
	calls, status := 0, 200
	monitor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(status)
	}))
	defer monitor.Close()
	beat := newPanelBeat()
	store := beatStore{}
	beat.settings = store
	ctx := context.Background()
	beat.beat(ctx, time.Now())
	if calls != 0 {
		t.Fatal("beat without an address")
	}
	_ = store.SetJSON(ctx, panelBeatKey, panelBeatSettings{Enabled: true, URL: monitor.URL + "/secret"})
	beat.beat(ctx, time.Now())
	if calls != 1 || beat.problem != "" || beat.lastOK.IsZero() || *beat.alerted {
		t.Fatalf("%d %q", calls, beat.problem)
	}
	status = 302
	for range beatTolerance - 1 {
		beat.beat(ctx, time.Now())
	}
	if *beat.alerted || beat.problem != "HTTP 302" {
		t.Fatalf("alerted too early: %q", beat.problem)
	}
	beat.beat(ctx, time.Now())
	if !*beat.alerted {
		t.Fatal("no alert")
	}
	monitor.Close()
	beat.beat(ctx, time.Now())
	if beat.problem == "" || strings.Contains(beat.problem, "secret") {
		t.Fatalf("%q", beat.problem)
	}
	status = 200
	_ = store.SetJSON(ctx, panelBeatKey, panelBeatSettings{})
	beat.beat(ctx, time.Now())
	if *beat.alerted {
		t.Fatal("the alert outlived the setting")
	}
	for address, want := range map[string]bool{"https://hc-ping.com/x": true, "http://192.168.1.5:3001/api/push/x": true, "ftp://a/b": false, "http://169.254.169.254/": false, "https://u:p@a/": false, "hc-ping.com": false} {
		if validBeatURL(address) != want {
			t.Errorf("%s", address)
		}
	}
}

func TestTrafficSignal(t *testing.T) {
	const gib = int64(1) << 30
	plan := monitoring.HostPlan{TrafficLimitBytes: 100 * gib, TrafficResetDay: 1}
	at := func(day int) time.Time { return time.Date(2026, 11, day, 12, 0, 0, 0, time.Local) }
	for _, c := range []struct {
		used  int64
		day   int
		level string
	}{
		{10, 10, ""}, {40, 2, ""}, // fast, but too early to tell
		{55, 8, "warning"}, // runs out on the 14th
		{55, 25, ""}, {85, 29, "warning"}, {100, 29, "critical"},
	} {
		signal := trafficSignal("h", "web", plan, &monitoring.HostTraffic{PeriodStart: "2026-11-01", UsedBytes: c.used * gib}, at(c.day))
		if signal.Resolved != (c.level == "") || c.level != "" && signal.Level != c.level {
			t.Errorf("%+v: %+v", c, signal)
		}
	}
	if !trafficSignal("h", "web", monitoring.HostPlan{}, &monitoring.HostTraffic{UsedBytes: gib}, at(9)).Resolved {
		t.Error("a host without a limit has no alert")
	}
}

func TestUpdateSignals(t *testing.T) {
	ok := updateSignals(autoupdate.Run{HostID: "h", State: autoupdate.StateDone, RebootRequired: true}, "web")
	if len(ok) != 2 || !ok[0].Resolved || ok[1].Resolved {
		t.Fatalf("%+v", ok)
	}
	broken := updateSignals(autoupdate.Run{HostID: "h", State: autoupdate.StateDone, BrokenServices: []string{"nginx.service"}}, "web")
	if broken[0].Resolved || !strings.Contains(broken[0].Text, "nginx.service") || !broken[1].Resolved {
		t.Fatalf("%+v", broken)
	}
	if missed := updateSignals(autoupdate.Run{HostID: "h", State: autoupdate.StateMissed, Error: "offline"}, "web"); len(missed) != 1 || missed[0].Resolved {
		t.Fatalf("%+v", missed)
	}
}
