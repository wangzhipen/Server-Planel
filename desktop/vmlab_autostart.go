package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// labAutostartDelay is the default wait between machines starting with the
// computer: a database before the application that uses it, cluster nodes
// one after another, and Windows not starved while it is still starting.
const (
	labAutostartDelay    = 20 * time.Second
	labAutostartDelayMax = 600
)

// windowsBoot is when Windows started, to the minute.
func windowsBoot() time.Time {
	ticks, _, _ := procGetTickCount64.Call()
	return time.Now().Add(-time.Duration(ticks) * time.Millisecond).Truncate(time.Minute)
}

// autostartQueue are the machines that start with the computer, in order.
func autostartQueue(machines []labVM) []labVM {
	var queue []labVM
	for _, vm := range machines {
		if vm.Autostart && !vm.Building {
			queue = append(queue, vm)
		}
	}
	sort.SliceStable(queue, func(a, b int) bool {
		if queue[a].AutostartOrder != queue[b].AutostartOrder {
			return queue[a].AutostartOrder < queue[b].AutostartOrder
		}
		return queue[a].CreatedAt.Before(queue[b].CreatedAt)
	})
	return queue
}

func (l *Lab) autostartDelay() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.settings.AutostartDelaySec > 0:
		return time.Duration(l.settings.AutostartDelaySec) * time.Second
	case l.settings.AutostartDelaySec < 0:
		return 0
	}
	return labAutostartDelay
}

// autostartMachines starts the machines set to start with the computer, once
// per Windows boot, in their order and a delay apart: a client restart or
// update leaves machines the user shut down as they are.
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
	started := 0
	for _, vm := range autostartQueue(l.machines()) {
		if l.running(vm) {
			continue
		}
		if started > 0 {
			time.Sleep(l.autostartDelay())
		}
		if err := l.start(vm.ID); err != nil {
			logf("vmlab: autostart %s: %v", vm.Name, err)
			failed = append(failed, vm.Name+": "+err.Error())
			continue
		}
		started++
	}
	if len(failed) > 0 && l.notify != nil {
		l.notify("有虚拟机没能随电脑启动", strings.Join(failed, "\n"),
			fmt.Sprintf("%d machines did not start with the computer", len(failed)), strings.Join(failed, "\n"), "warning")
	}
	return failed
}

// setAutostartOrder sets the order of the machines in ids (the first starts
// first) and the delay between them.
func (l *Lab) setAutostartOrder(ids []string, delaySec int) error {
	if delaySec < 0 || delaySec > labAutostartDelayMax {
		return fmt.Errorf("wait 0 to %d seconds between machines", labAutostartDelayMax)
	}
	position := map[string]int{}
	for index, id := range ids {
		if _, err := l.machine(id); err != nil {
			return errors.New("unknown machine in the order")
		}
		position[id] = index + 1
	}
	for id, order := range position {
		if err := l.updateMachine(id, func(vm *labVM) { vm.AutostartOrder = order }); err != nil {
			return err
		}
	}
	l.mu.Lock()
	l.settings.AutostartDelaySec = delaySec
	if delaySec == 0 {
		// 0 means "one right after another"; kept apart from "not set".
		l.settings.AutostartDelaySec = -1
	}
	l.mu.Unlock()
	return l.saveSettings()
}

// autostartDelaySec is the delay the page shows.
func (l *Lab) autostartDelaySec() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.settings.AutostartDelaySec < 0:
		return 0
	case l.settings.AutostartDelaySec == 0:
		return int(labAutostartDelay / time.Second)
	}
	return l.settings.AutostartDelaySec
}
