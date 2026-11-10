package main

import (
	"fmt"
	"strings"
	"time"
)

// windowsBoot is when Windows started, to the minute.
func windowsBoot() time.Time {
	ticks, _, _ := procGetTickCount64.Call()
	return time.Now().Add(-time.Duration(ticks) * time.Millisecond).Truncate(time.Minute)
}

// autostartMachines starts the machines set to start with the computer, once
// per Windows boot: a client restart or update leaves machines the user shut
// down as they are.
func (l *Lab) autostartMachines(boot time.Time) []string {
	l.mu.Lock()
	last := l.settings.AutostartBoot
	if !last.IsZero() && boot.Sub(last).Abs() < 3*time.Minute {
		l.mu.Unlock()
		return nil
	}
	l.settings.AutostartBoot = boot
	l.mu.Unlock()
	_ = l.saveSettings()
	var failed []string
	for _, vm := range l.machines() {
		if !vm.Autostart || l.running(vm) {
			continue
		}
		if err := l.start(vm.ID); err != nil {
			logf("vmlab: autostart %s: %v", vm.Name, err)
			failed = append(failed, vm.Name+": "+err.Error())
		}
	}
	if len(failed) > 0 && l.notify != nil {
		l.notify("有虚拟机没能随电脑启动", strings.Join(failed, "\n"),
			fmt.Sprintf("%d machines did not start with the computer", len(failed)), strings.Join(failed, "\n"), "warning")
	}
	return failed
}
