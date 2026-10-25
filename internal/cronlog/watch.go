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
}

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
