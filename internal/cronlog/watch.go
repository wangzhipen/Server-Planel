package cronlog

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Watcher turns failed runs of panel-created cron tasks (those that keep a
// run log) into alerts, and a later successful run into the recovery. It
// reads each host's latest runs every few minutes through the same
// execution channel as the log viewer.
type Watcher struct {
	Service *Service
	// Hosts lists the hosts to watch (online Linux hosts).
	Hosts func(ctx context.Context) []string
	// Fire reports a failure (resolved=false) or a recovery.
	Fire     func(ctx context.Context, hostID, key, title, text string, resolved bool)
	Interval time.Duration

	mu   sync.Mutex
	seen map[string]string // key -> finish time of the last run handled
	// schedules remembers when each schedule was first seen, so a task
	// created or edited a moment ago is not late for a time before that.
	schedules map[string]seenSchedule
	missed    map[string]bool // key -> a missed-run alert is open
}

type seenSchedule struct {
	expr  string
	since time.Time
}

// MissedKey is the alert key of a task's missed runs.
func MissedKey(key string) string { return key + ":missed" }

// Key identifies one task on one host.
func Key(hostID string, run Run) string { return hostID + ":" + run.Scope + ":" + run.Name }

// Start checks every Interval (default 5 minutes) until ctx ends.
func (w *Watcher) Start(ctx context.Context) {
	if w == nil || w.Service == nil || w.Hosts == nil || w.Fire == nil {
		return
	}
	interval := w.Interval
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	go func() {
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			for _, hostID := range w.Hosts(ctx) {
				if ctx.Err() != nil {
					return
				}
				checkCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
				_ = w.Check(checkCtx, hostID)
				cancel()
			}
			timer.Reset(interval)
		}
	}()
}

// Check reads one host's latest runs and reports what changed.
func (w *Watcher) Check(ctx context.Context, hostID string) error {
	runs, err := w.Service.Status(ctx, hostID)
	if err != nil {
		return err
	}
	w.mu.Lock()
	if w.seen == nil {
		w.seen = map[string]string{}
	}
	type change struct {
		run Run
		key string
	}
	var changes []change
	for _, run := range runs {
		if run.ExitCode == nil || run.Running {
			continue
		}
		key := Key(hostID, run)
		if w.seen[key] == run.Finished {
			continue
		}
		w.seen[key] = run.Finished
		changes = append(changes, change{run: run, key: key})
	}
	w.mu.Unlock()
	w.checkMissed(ctx, hostID, runs)
	for _, item := range changes {
		code := *item.run.ExitCode
		scope := "用户任务 / user task"
		if item.run.Scope == "system" {
			scope = "系统任务 / system task"
		}
		if code != 0 {
			title := fmt.Sprintf("定时任务失败：%s / Cron task failed: %s", item.run.Name, item.run.Name)
			text := fmt.Sprintf("%s，退出码 %d，结束于 %s（主机时间）/ exit code %d at %s (host time)\n在「定时任务」页查看执行日志 / See the run log on the Cron page.", scope, code, item.run.Finished, code, item.run.Finished)
			w.Fire(ctx, hostID, item.key, title, text, false)
			continue
		}
		title := fmt.Sprintf("定时任务已恢复：%s / Cron task recovered: %s", item.run.Name, item.run.Name)
		w.Fire(ctx, hostID, item.key, title, fmt.Sprintf("%s，最近一次执行成功（%s）/ the latest run succeeded (%s)", scope, item.run.Finished, item.run.Finished), true)
	}
	return nil
}

// checkMissed raises an alert for each logged task that cron did not start
// when it was due, and resolves it once the task starts again. Without the
// schedules (an old host, a failed read) nothing is decided either way.
func (w *Watcher) checkMissed(ctx context.Context, hostID string, runs []Run) {
	schedules, now, err := w.Service.Schedules(ctx, hostID)
	if err != nil || now.IsZero() {
		return
	}
	type alert struct {
		key, title, text string
		resolved         bool
	}
	var alerts []alert
	w.mu.Lock()
	if w.schedules == nil {
		w.schedules, w.missed = map[string]seenSchedule{}, map[string]bool{}
	}
	for _, run := range runs {
		key := Key(hostID, run)
		expr, ok := schedules[run.Scope+":"+run.Name]
		schedule, err := ParseSchedule(expr)
		fired, hasFired := lastFired(run)
		if !ok || err != nil || !hasFired {
			// Deleted, disabled or @reboot: whatever was open is over.
			if w.missed[key] {
				delete(w.missed, key)
				alerts = append(alerts, alert{key: MissedKey(key), title: missedTitle(run, true), text: "任务已停用或删除 / the task was disabled or removed", resolved: true})
			}
			delete(w.schedules, key)
			continue
		}
		seen := w.schedules[key]
		if seen.expr != expr {
			seen = seenSchedule{expr: expr, since: now}
			w.schedules[key] = seen
		}
		due, late := missedRun(schedule, fired, seen.since, now)
		switch {
		case late && !w.missed[key]:
			w.missed[key] = true
			alerts = append(alerts, alert{key: MissedKey(key), title: missedTitle(run, false), text: fmt.Sprintf("%s：应在 %s 执行（%s），最近一次开始于 %s（主机时间）。请检查 cron 服务是否在运行、主机是否关过机。/ %s: due at %s (%s); last started at %s (host time). Check that the cron service is running and whether the host was off.", scopeLabel(run), due.Format("2006-01-02 15:04"), expr, fired.Format("2006-01-02 15:04"), scopeLabel(run), due.Format("2006-01-02 15:04"), expr, fired.Format("2006-01-02 15:04"))})
		case !late && w.missed[key]:
			delete(w.missed, key)
			alerts = append(alerts, alert{key: MissedKey(key), title: missedTitle(run, true), text: fmt.Sprintf("最近一次开始于 %s / last started at %s", fired.Format("2006-01-02 15:04"), fired.Format("2006-01-02 15:04")), resolved: true})
		}
	}
	w.mu.Unlock()
	for _, item := range alerts {
		w.Fire(ctx, hostID, item.key, item.title, item.text, item.resolved)
	}
}

func missedTitle(run Run, resolved bool) string {
	if resolved {
		return fmt.Sprintf("定时任务已按时执行：%s / Cron task on schedule again: %s", run.Name, run.Name)
	}
	return fmt.Sprintf("定时任务没有按时执行：%s / Cron task did not run on time: %s", run.Name, run.Name)
}

func scopeLabel(run Run) string {
	if run.Scope == "system" {
		return "系统任务 / system task"
	}
	return "用户任务 / user task"
}
