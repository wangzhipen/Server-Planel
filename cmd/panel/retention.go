package main

import (
	"context"
	"database/sql"
	"log"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/logcenter"
	"github.com/dapenginfo/server-panel-v4/internal/retention"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

type retentionWorker struct {
	database   *sql.DB
	settings   *settings.Service
	tasks      *taskcenter.Service
	logs       *logcenter.Service
	artifacts  *software.ArtifactManager
}

// run applies the settings page's retention days and the fixed limits.
func (w retentionWorker) run(ctx context.Context) {
	value, err := w.settings.Panel(ctx)
	if err != nil {
		log.Printf("retention: read settings: %v", err)
		return
	}
	now := time.Now()
	if value.SoftwareTaskRetentionDays > 0 {
		for {
			report, err := w.tasks.Prune(ctx, taskcenter.RetentionPolicy{KeepFor: time.Duration(value.SoftwareTaskRetentionDays) * 24 * time.Hour, BatchSize: 500})
			if err != nil {
				log.Printf("retention: tasks: %v", err)
				break
			}
			if report.Deleted < 500 || ctx.Err() != nil {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	if value.SoftwareTaskLogRetentionDays > 0 {
		if _, err := w.logs.PurgeBefore(ctx, now.AddDate(0, 0, -value.SoftwareTaskLogRetentionDays)); err != nil {
			log.Printf("retention: system log: %v", err)
		}
	}
	if removed := retention.Apply(ctx, w.database, retention.Rules(retention.Days{TaskLogs: value.SoftwareTaskLogRetentionDays, Alerts: value.AlertHistoryRetentionDays}), now); removed > 0 {
		log.Printf("retention: removed %d old rows", removed)
	}
	if err := w.artifacts.Cleanup(now); err != nil {
		log.Printf("retention: package cache: %v", err)
	}
}

// startRetentionWorker runs daily, the first time some minutes after a start so
// it does not add to the load of starting up.
func startRetentionWorker(ctx context.Context, worker retentionWorker) {
	go func() {
		timer := time.NewTimer(10 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			worker.run(ctx)
			timer.Reset(24 * time.Hour)
		}
	}()
}

type sweeper interface{ Sweep() }

// startSweepWorker drops expired in-memory entries that nothing asks about again.
func startSweepWorker(ctx context.Context, desktop interface{ SweepExpired() int }, sessions sweeper, leases interface{ Sweep() int }) {
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				desktop.SweepExpired()
				sessions.Sweep()
				leases.Sweep()
			}
		}
	}()
}
