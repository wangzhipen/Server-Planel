//go:build windows

package main

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// Idle power saving: a machine can be paused or shut down by itself after
// a set time with no console open, almost no processor use and almost no
// network traffic. It is off unless turned on for the machine.

const (
	labEventIdle   = "idle"
	labIdleCPU     = 5.0      // percent of the machine's CPUs
	labIdleNetwork = 20 << 10 // bytes per second, in and out together
)

var labIdleMinutes = []int{15, 30, 60, 120, 240}

// labConsoles counts the consoles open on each machine in the client.
type labConsoleCount struct {
	mu   sync.Mutex
	open map[string]int
}

var labConsoles = labConsoleCount{open: map[string]int{}}

func (c *labConsoleCount) enter(id string) {
	c.mu.Lock()
	c.open[id]++
	c.mu.Unlock()
}

func (c *labConsoleCount) leave(id string) {
	c.mu.Lock()
	if c.open[id]--; c.open[id] <= 0 {
		delete(c.open, id)
	}
	c.mu.Unlock()
}

func (c *labConsoleCount) count(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.open[id]
}

// labIdleSince is when each running machine last became quiet.
var labIdleSince = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

func quietSample(sample *labSample) bool {
	return sample != nil && sample.CPU < labIdleCPU && (!sample.HasNet || sample.RxBps+sample.TxBps < labIdleNetwork)
}

// checkIdle runs after each sample of a running machine.
func (l *Lab) checkIdle(vm labVM, now time.Time) {
	labIdleSince.Lock()
	defer labIdleSince.Unlock()
	if vm.IdleMinutes <= 0 || labConsoles.count(vm.ID) > 0 || l.isBusy(vm.ID) || !quietSample(labStats.latest(vm.ID)) {
		delete(labIdleSince.at, vm.ID)
		return
	}
	since, ok := labIdleSince.at[vm.ID]
	if !ok {
		labIdleSince.at[vm.ID] = now
		return
	}
	if now.Sub(since) < time.Duration(vm.IdleMinutes)*time.Minute {
		return
	}
	delete(labIdleSince.at, vm.ID)
	detail := fmt.Sprintf("idle for %d minutes", vm.IdleMinutes)
	var err error
	if vm.IdleAction == "shutdown" {
		if err = l.updateMachine(vm.ID, func(vm *labVM) { vm.Want = "stopped" }); err == nil {
			err = askShutdown(vm)
		}
		detail = "shut down: " + detail
	} else {
		_, err = qmp(vm.QMPPort, "stop", nil)
		detail = "paused: " + detail
	}
	if err != nil {
		logf("vmlab: %s idle action failed: %v", vm.ID, err)
		return
	}
	l.recordEvent(vm.ID, labEventIdle, detail, nil)
}

// forgetIdle drops what is known about machines that are no longer running.
func forgetIdle(live map[string]bool) {
	labIdleSince.Lock()
	for id := range labIdleSince.at {
		if !live[id] {
			delete(labIdleSince.at, id)
		}
	}
	labIdleSince.Unlock()
}

func (l *Lab) setIdle(id string, minutes int, action string) error {
	valid := minutes == 0
	for _, choice := range labIdleMinutes {
		valid = valid || minutes == choice
	}
	switch {
	case !valid:
		return errors.New("choose one of the idle times in the list")
	case action != "pause" && action != "shutdown":
		return errors.New("choose pause or shut down")
	}
	if _, err := l.machine(id); err != nil {
		return err
	}
	err := l.updateMachine(id, func(vm *labVM) { vm.IdleMinutes, vm.IdleAction = minutes, action })
	if err == nil {
		detail := "off"
		if minutes > 0 {
			detail = fmt.Sprintf("%s after %d minutes idle", action, minutes)
		}
		l.remember(id, labHistory{Kind: "settings:idle", Detail: detail})
	}
	return err
}

// labJobNames are the jobs worth a notification when they end after a while,
// so a long wait can happen with the window in the background.
var labJobNames = map[string][2]string{
	"scenario": {"场景", "Scenario"}, "create": {"新建虚拟机", "Creating a machine"}, "clone": {"克隆", "Cloning"},
	"export": {"导出", "Exporting"}, "import": {"导入", "Importing"}, "template": {"制作模板", "Making a template"},
	"image": {"下载镜像", "Downloading an image"}, "download": {"下载文件", "Downloading a file"}, "engine": {"安装 QEMU", "Installing QEMU"},
}

// labNotifyAfter is how long a job runs before its end is worth telling.
const labNotifyAfter = 2 * time.Minute

func (l *Lab) notifyJob(job labJob) {
	names, ok := labJobNames[job.Kind]
	if !ok || l.notify == nil || (job.Kind != "scenario" && job.Finished.Sub(job.Started) < labNotifyAfter) {
		return
	}
	if job.quiet || job.State == "cancelled" {
		// The user stopped it here and needs no notification about it.
		return
	}
	if job.State == "failed" {
		l.notify(names[0]+"没有完成", clip(job.Error, 200), names[1]+" failed", clip(job.Error, 200), "warning")
		return
	}
	l.notify(names[0]+"已完成", clip(job.Message, 200), names[1]+" finished", clip(job.Message, 200), "")
}
