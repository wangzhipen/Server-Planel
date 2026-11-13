//go:build windows

package main

import (
	"strings"
	"testing"
)

func TestTrayHostLine(t *testing.T) {
	saved := app
	defer func() { app = saved }()
	app = &App{config: &Config{Lang: "en-US"}}
	cpu, memory := 42.4, 71.0
	line := trayHost{Name: "web01", Online: true, CPU: &cpu, Memory: &memory, Alerts: 2}.menuLabel()
	if line != "web01\tCPU 42% · mem 71% · 2 alerts" {
		t.Errorf("online host: %q", line)
	}
	if line := (trayHost{Name: "web02"}).menuLabel(); !strings.HasSuffix(line, "\toffline") {
		t.Errorf("offline host: %q", line)
	}
}

func TestTrayHostsNeedingALookComeFirst(t *testing.T) {
	hosts := []trayHost{
		{Name: "a", Online: true, panel: "p1"},
		{Name: "b", Online: false, panel: "p1"},
		{Name: "c", Online: true, panel: "p2", Alerts: 1},
		{Name: "d", Online: true, panel: "p1", Alerts: 3},
	}
	names := []string{}
	for _, host := range sortForMenu(hosts) {
		names = append(names, host.Name)
	}
	if got := strings.Join(names, ""); got != "bdac" {
		t.Errorf("order %q, want bdac", got)
	}
}

func TestTrayHealthColor(t *testing.T) {
	tray := &Tray{}
	tray.report("p").hosts = []trayHost{{ID: "a", Online: true}}
	tray.sum()
	if got := tray.health(); got != "ok" {
		t.Fatalf("health %q", got)
	}
	tray.report("p").alerts = 2
	tray.sum()
	if got := tray.health(); got != "warning" {
		t.Fatalf("health %q", got)
	}
	tray.report("p").critical = 1
	tray.sum()
	if got := tray.health(); got != "critical" {
		t.Fatalf("health %q", got)
	}
	tray.report("p").alerts, tray.report("p").critical = 0, 0
	tray.report("q").down = true
	tray.sum()
	if got := tray.health(); got != "critical" {
		t.Fatalf("health %q", got)
	}
}

// AI changes waiting for confirmation (plan CA4) count per panel, turn the
// tray dot amber and lead to the first panel that has some.
func TestTrayCountsWaitingAIChangesPerPanel(t *testing.T) {
	tray := &Tray{}
	tray.report("p").hosts = []trayHost{{ID: "a", Online: true}}
	tray.report("q").waiting = 2
	tray.report("r").waiting = 1
	tray.sum()
	if tray.waiting != 3 {
		t.Fatalf("waiting %d, want 3", tray.waiting)
	}
	if got := tray.health(); got != "warning" {
		t.Fatalf("health %q, want warning", got)
	}
	if got := tray.firstWithWaiting(); got != "q" {
		t.Fatalf("first panel with waiting changes %q, want q", got)
	}
	// One panel's report never replaces another's.
	tray.report("q").waiting = 0
	tray.sum()
	if tray.waiting != 1 || tray.firstWithWaiting() != "r" {
		t.Fatalf("after q cleared: waiting %d, first %q", tray.waiting, tray.firstWithWaiting())
	}
}
