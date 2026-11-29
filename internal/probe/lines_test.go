package probe

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func pingOutput(loss int, avg float64) string {
	if loss >= 100 {
		return "__PING__\n10 packets transmitted, 0 received, 100% packet loss\n"
	}
	return fmt.Sprintf("__PING__\n100 packets transmitted, %d received, %d%% packet loss, time 9000ms\nrtt min/avg/max/mdev = %.1f/%.1f/%.1f/1.0 ms\n", 100-loss, loss, avg, avg, avg)
}

func lineService(t *testing.T, answer func(command string) string) *Service {
	t.Helper()
	service := newTestService(t)
	service.Hosts = func(context.Context) []Node {
		return []Node{{ID: "h1", Name: "tokyo", Kind: "host", Online: true}}
	}
	service.Runner = func(_ context.Context, _, command string, _ time.Duration) (string, int, error) {
		return answer(command), 0, nil
	}
	return service
}

// A target that drops ICMP must not become the host's line while another of the
// carrier's addresses answers: that would show blocked ping as packet loss.
func TestSetupCarrierLinesKeepsTheBestTargetOfEachCarrier(t *testing.T) {
	ctx := context.Background()
	service := lineService(t, func(command string) string {
		switch {
		case strings.Contains(command, "zj-cu-"):
			return pingOutput(100, 0)
		case strings.Contains(command, "sc-cu-"):
			return pingOutput(0, 90)
		case strings.Contains(command, "hb-cu-"):
			return pingOutput(0, 60)
		case strings.Contains(command, "ha-cu-"):
			return pingOutput(25, 10)
		case strings.Contains(command, "-cm-"):
			return pingOutput(100, 0)
		}
		return pingOutput(0, 50)
	})
	choices, err := service.SetupCarrierLines(ctx, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if len(choices) != 3 {
		t.Fatalf("choices=%+v", choices)
	}
	if unicom := choices[0]; unicom.Carrier != CarrierUnicom || !unicom.Reachable || !strings.HasPrefix(unicom.Target, "hb-cu-") {
		t.Fatalf("unicom=%+v", unicom)
	}
	if mobile := choices[2]; mobile.Carrier != CarrierMobile || mobile.Reachable || mobile.CheckID == "" {
		t.Fatalf("an unreachable carrier still gets its line, reported as such: %+v", mobile)
	}
	checks, err := service.Store.Checks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 3 {
		t.Fatalf("checks=%+v", checks)
	}
	for _, check := range checks {
		if check.Line == "" || check.Interval != lineInterval || check.Spec.Count != linePackets || len(check.Nodes) != 1 {
			t.Fatalf("check=%+v", check)
		}
	}
	// Picking again replaces the target rather than adding a line.
	if _, err := service.SetupCarrierLines(ctx, "h1"); err != nil {
		t.Fatal(err)
	}
	if checks, _ = service.Store.Checks(ctx); len(checks) != 3 {
		t.Fatalf("after second setup: %+v", checks)
	}
	lines, err := service.HostLines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines["h1"]) != 3 || lines["h1"][0].Carrier == "" || lines["h1"][0].Target == "" {
		t.Fatalf("lines=%+v", lines)
	}
}

func TestSetupCarrierLinesRefusesPublicNodes(t *testing.T) {
	service := lineService(t, func(string) string { return "" })
	if _, err := service.SetupCarrierLines(context.Background(), "public:asia"); err == nil {
		t.Fatal("a public node has no carrier lines of its own")
	}
}

// A line is watched, never alerted on, and no outage is recorded for it.
func TestCarrierLineNeverAlerts(t *testing.T) {
	ctx := context.Background()
	failing := false
	service := lineService(t, func(string) string {
		if failing {
			return pingOutput(100, 0)
		}
		return pingOutput(0, 40)
	})
	var mu sync.Mutex
	alerts := 0
	service.Notify = func(Alert) int { mu.Lock(); alerts++; mu.Unlock(); return 1 }
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	check, err := service.Save(ctx, Check{Name: "三网", Spec: Spec{Kind: KindPing, Target: "line.example"}, Nodes: []string{"h1"}, Interval: lineInterval, Enabled: true, Line: CarrierTelecom})
	if err != nil {
		t.Fatal(err)
	}
	if check.Line != CarrierTelecom {
		t.Fatalf("check=%+v", check)
	}
	failing = true
	for run := 0; run < 4; run++ {
		now = now.Add(5 * time.Minute)
		if check, err = service.RunNow(ctx, check.ID); err != nil {
			t.Fatal(err)
		}
	}
	if check.State != "down" {
		t.Fatalf("the check still reports what it saw: %+v", check)
	}
	failing = false
	now = now.Add(5 * time.Minute)
	if check, err = service.RunNow(ctx, check.ID); err != nil {
		t.Fatal(err)
	}
	if check.State != "up" {
		t.Fatalf("check=%+v", check)
	}
	mu.Lock()
	defer mu.Unlock()
	if alerts != 0 {
		t.Fatalf("alerts=%d", alerts)
	}
	incidents, err := service.Store.Incidents(ctx, check.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(incidents) != 0 {
		t.Fatalf("incidents=%+v", incidents)
	}
}

// Editing a line on the probe page must not turn it into an ordinary check.
func TestSavingALineKeepsItALine(t *testing.T) {
	ctx := context.Background()
	service := lineService(t, func(string) string { return pingOutput(0, 40) })
	check, err := service.Save(ctx, Check{Name: "三网", Spec: Spec{Kind: KindPing, Target: "line.example"}, Nodes: []string{"h1"}, Interval: lineInterval, Enabled: true, Line: CarrierMobile})
	if err != nil {
		t.Fatal(err)
	}
	check.Line = ""
	check.Name = "renamed"
	saved, err := service.Save(ctx, check)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Line != CarrierMobile {
		t.Fatalf("saved=%+v", saved)
	}
}

// The overview must not wait on a place lookup: the first read has nothing, a
// later one has it, and a host with no public address simply has no flag.
func TestHostPlacesAnswersWithoutWaiting(t *testing.T) {
	service := newTestService(t)
	service.NodeAddress = func(context.Context, string) string { return "10.0.0.5" }
	if places := service.HostPlaces([]string{"h1"}); len(places) != 0 {
		t.Fatalf("places=%+v", places)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		service.placeMu.Lock()
		busy := service.placesBusy
		service.placeMu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("lookup never finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if places := service.HostPlaces([]string{"h1"}); len(places) != 0 {
		t.Fatalf("a private address has no place: %+v", places)
	}
}

// The panel may not send ICMP itself; its lines then ping through the panel
// server's own Agent instead of being skipped forever.
func TestPanelPingGoesThroughItsOwnAgent(t *testing.T) {
	ctx := context.Background()
	service := lineService(t, func(string) string { return pingOutput(0, 42) })
	service.Hosts = func(context.Context) []Node {
		return []Node{{ID: "h1", Name: "web01", Kind: "host", Online: true}, {ID: "pc", Name: "PC", Kind: "host", Online: true}, {ID: "self", Name: "面板主机", Kind: "host", Online: true}}
	}
	service.NodeAddress = func(_ context.Context, id string) string {
		if id == "self" {
			return "127.0.0.1"
		}
		if id == "pc" {
			return "127.0.0.2"
		}
		return "10.0.0.5"
	}
	saved := panelRunLocal
	panelRunLocal = func(context.Context, Spec) Result { return Result{Skipped: true, Error: "本机不允许发送 ICMP"} }
	defer func() { panelRunLocal = saved }()
	spec, err := Spec{Kind: KindPing, Target: "93.184.216.34", Count: 4, Timeout: 8}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	result := service.runPanel(ctx, spec)
	if result.Skipped || !result.OK || result.Node != PanelNode || result.Detail["via"] != "面板主机" {
		t.Fatalf("panel ping: %+v", result)
	}
	// Without such a host it stays skipped, with the reason.
	service.NodeAddress = func(context.Context, string) string { return "10.0.0.5" }
	if result := service.runPanel(ctx, spec); !result.Skipped {
		t.Fatalf("no local Agent: %+v", result)
	}
}
