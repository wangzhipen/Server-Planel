package web

import (
	"context"
	"os"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
)

// panelBackupStale is how long the panel may go without a successful backup
// of its own data before it says so: one missed night is allowed.
const panelBackupStale = 48 * time.Hour

// watchPanelBackups alerts, every hour, when the panel's own nightly backup
// failed or stopped running, or its weekly restore drill failed, and closes
// the alert once that is fixed. Panels without the backup timer (development
// machines) are left alone.
func watchPanelBackups(hub *alerthub.Hub, store panelbackup.Store) {
	if hub == nil || !panelbackup.Scheduled() {
		return
	}
	for {
		for _, signal := range panelBackupSignals(store, time.Now()) {
			hub.Fire(context.Background(), signal)
		}
		time.Sleep(time.Hour)
	}
}

func panelBackupSignals(store panelbackup.Store, now time.Time) []alerthub.Signal {
	backup := alerthub.Signal{Source: "panel", Key: "panel-backup", Level: "warning", Title: "面板数据备份没有成功 / The panel's own backup is failing", NoAI: true, Resolved: true}
	if last, ok := store.Last(); ok {
		at, _ := time.Parse(time.RFC3339, last.Time)
		switch {
		case !last.OK:
			backup.Resolved = false
			backup.Text = stamped("最近一次面板数据备份失败：" + last.Message + "。可在设置 → 系统 → 面板数据备份查看，或在面板主机上运行 journalctl -u server-panel-backup。\nThe last backup of the panel's data failed: " + last.Message + ".")
		case !at.IsZero() && now.Sub(at) > panelBackupStale:
			backup.Resolved = false
			backup.Text = stamped("面板数据已超过 2 天没有成功备份（上次 " + at.Local().Format("2006-01-02 15:04") + "）。检查面板主机上的 server-panel-backup.timer。\nThe panel's data has not been backed up for over 2 days; check server-panel-backup.timer on the panel host.")
		}
	}
	drill := alerthub.Signal{Source: "panel", Key: "panel-backup-drill", Level: "warning", Title: "面板备份恢复演练失败 / The panel backup restore drill failed", NoAI: true, Resolved: true}
	if last, ok := store.Drill(); ok && !last.OK {
		drill.Resolved = false
		drill.Text = stamped("每周的恢复演练没能把备份 " + last.File + " 恢复到临时数据库：" + last.Message + "。这份备份在需要时可能无法使用，请尽快检查。\nThe weekly drill could not restore " + last.File + " into a throwaway database: " + last.Message + ".")
	}
	return []alerthub.Signal{backup, drill}
}

func panelBackupStore() panelbackup.Store {
	return panelbackup.Store{Dir: os.Getenv("PANEL_BACKUP_DIR")}
}

// panelCopies is the list of computers that keep copies of the panel's
// backups; without a settings store there is none.
func panelCopies(services Services) *panelbackup.Copies {
	if services.Settings == nil || services.Settings.Store == nil {
		return nil
	}
	return &panelbackup.Copies{KV: services.Settings.Store}
}

// watchPanelCopies alerts, every hour, when a computer that keeps copies of
// the panel's backups has stored none for days, or could not restore one.
func watchPanelCopies(hub *alerthub.Hub, copies *panelbackup.Copies) {
	if hub == nil || copies == nil {
		return
	}
	known := map[string]bool{}
	for {
		ctx := context.Background()
		if list, err := copies.List(ctx); err == nil {
			for _, signal := range panelCopySignals(list, known, time.Now()) {
				hub.Fire(ctx, signal)
			}
		}
		time.Sleep(time.Hour)
	}
}

// panelCopySignals also closes the alerts of computers removed since the
// last call (known).
func panelCopySignals(list []panelbackup.ComputerCopy, known map[string]bool, now time.Time) []alerthub.Signal {
	signals := []alerthub.Signal{}
	listed := map[string]bool{}
	for _, item := range list {
		listed[item.ID], known[item.ID] = true, true
		stale := alerthub.Signal{Source: "panel", Key: "panel-copy:" + item.ID, Level: "warning", Title: "电脑上的面板备份没有更新 / Panel backups on a computer are out of date", NoAI: true, Resolved: !item.Stale(now)}
		if !stale.Resolved {
			last, lastEn := "还没有成功过", "none so far"
			if !item.At.IsZero() {
				at := item.At.Local().Format("2006-01-02 15:04")
				last, lastEn = "上次 "+at, "last "+at
			}
			problem := ""
			if item.Problem != "" {
				problem = "最近的错误：" + item.Problem + "。"
			}
			stale.Text = stamped("电脑「" + item.Computer + "」已超过 3 天没有保存新的面板备份（" + last + "）。" + problem + "打开那台电脑上的桌面客户端并登录；不再使用那台电脑时，在「系统设置 → 面板数据备份」里移除它。\nThe computer " + item.Computer + " has stored no new panel backup for over 3 days (" + lastEn + "). Open the desktop client there and sign in, or remove the computer under System settings → Panel data backup.")
		}
		drill := alerthub.Signal{Source: "panel", Key: "panel-copy-drill:" + item.ID, Level: "warning", Title: "电脑上的面板备份恢复演练失败 / The restore drill of a computer's panel backup failed", NoAI: true, Resolved: item.Drill == nil || item.Drill.OK}
		if !drill.Resolved {
			drill.Text = stamped("电脑「" + item.Computer + "」没能在临时虚拟机里恢复 " + item.Drill.File + "：" + item.Drill.Message + "\nThe computer " + item.Computer + " could not restore " + item.Drill.File + " in a throwaway machine: " + item.Drill.Message)
		}
		signals = append(signals, stale, drill)
	}
	for id := range known {
		if !listed[id] {
			for _, key := range []string{"panel-copy:", "panel-copy-drill:"} {
				signals = append(signals, alerthub.Signal{Source: "panel", Key: key + id, NoAI: true, Resolved: true})
			}
			delete(known, id)
		}
	}
	return signals
}
