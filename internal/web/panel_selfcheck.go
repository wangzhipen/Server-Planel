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
