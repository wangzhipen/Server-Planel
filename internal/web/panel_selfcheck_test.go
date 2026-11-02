package web

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
)

func TestPanelBackupSignalsFollowLastRunAndDrill(t *testing.T) {
	dir := t.TempDir()
	store := panelbackup.Store{Dir: dir}
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	open := func() (bool, bool) {
		signals := panelBackupSignals(store, now)
		return !signals[0].Resolved, !signals[1].Resolved
	}

	if backup, drill := open(); backup || drill {
		t.Fatal("no runs yet should raise nothing")
	}
	write("last.json", `{"ok":true,"time":"2026-11-03T02:00:00Z"}`)
	write("drill.json", `{"ok":true,"time":"2026-11-03T02:05:00Z"}`)
	if backup, drill := open(); backup || drill {
		t.Fatal("a fresh good backup and drill should raise nothing")
	}
	write("last.json", `{"ok":true,"time":"2026-10-31T02:00:00Z"}`)
	if backup, _ := open(); !backup {
		t.Fatal("a backup older than two days should alert")
	}
	write("last.json", `{"ok":false,"time":"2026-11-03T02:00:00Z","message":"disk full"}`)
	write("drill.json", `{"ok":false,"time":"2026-11-03T02:05:00Z","file":"b.tar.gz","message":"pg_restore failed"}`)
	if backup, drill := open(); !backup || !drill {
		t.Fatal("a failed backup and a failed drill should both alert")
	}
}
