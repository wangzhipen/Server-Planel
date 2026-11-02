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
