package web

import (
	"os"
	"path/filepath"
	"strings"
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

func TestPanelCopySignals(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	known := map[string]bool{"gone": true}
	list := []panelbackup.ComputerCopy{
		{ID: "fresh", Computer: "PC-1", Since: now.AddDate(0, -1, 0), At: now.Add(-71 * time.Hour)},
		{ID: "late", Computer: "PC-2", Since: now.AddDate(0, -1, 0), At: now.Add(-73 * time.Hour), Problem: "disk-full"},
		{ID: "new", Computer: "PC-3", Since: now.Add(-time.Hour)},
		{ID: "broken", Computer: "PC-4", Since: now, Drill: &panelbackup.CopyDrill{File: "f", Message: "pg_restore: error"}},
	}
	open := map[string]string{}
	resolved := map[string]bool{}
	for _, signal := range panelCopySignals(list, known, now) {
		if signal.Resolved {
			resolved[signal.Key] = true
		} else {
			open[signal.Key] = signal.Text
		}
	}
	if len(open) != 2 || !strings.Contains(open["panel-copy:late"], "PC-2") || !strings.Contains(open["panel-copy:late"], "disk-full") || !strings.Contains(open["panel-copy-drill:broken"], "pg_restore") {
		t.Fatalf("open: %+v", open)
	}
	for _, key := range []string{"panel-copy:fresh", "panel-copy:new", "panel-copy:gone", "panel-copy-drill:gone", "panel-copy-drill:late"} {
		if !resolved[key] {
			t.Errorf("%s is not closed", key)
		}
	}
	if known["gone"] || !known["fresh"] {
		t.Errorf("known: %v", known)
	}
}
