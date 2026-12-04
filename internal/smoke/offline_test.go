package smoke

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// A host that was already offline before the upgrade is listed, not checked:
// "1 of 1 hosts passed" alone read as if every host were fine.
func TestReportListsHostsThatWereAlreadyOffline(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, statement := range []string{
		`CREATE TABLE hosts (id TEXT PRIMARY KEY, name TEXT, os TEXT, enabled INTEGER, connection_mode TEXT)`,
		`CREATE TABLE agents (host_id TEXT, last_heartbeat_at TEXT)`,
	} {
		if _, err := database.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	started := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	for _, host := range []struct {
		id, name, mode string
		enabled        int
		heartbeat      any
	}{
		{"online", "web-1", "agent", 1, started.Add(-30 * time.Second).Format(time.RFC3339Nano)},
		{"gone", "window-10-home", "agent", 1, started.Add(-3 * time.Hour).Format(time.RFC3339Nano)},
		{"disabled", "old", "agent", 0, started.Add(-3 * time.Hour).Format(time.RFC3339Nano)},
		{"direct", "ssh-only", "direct", 1, started.Add(-3 * time.Hour).Format(time.RFC3339Nano)},
		{"never", "never-connected", "agent", 1, nil},
	} {
		if _, err := database.Exec(`INSERT INTO hosts VALUES (?,?,?,?,?)`, host.id, host.name, "linux", host.enabled, host.mode); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(`INSERT INTO agents VALUES (?,?)`, host.id, host.heartbeat); err != nil {
			t.Fatal(err)
		}
	}
	runner := &Runner{DB: database, Started: started, Dir: t.TempDir(), Wait: time.Millisecond}
	list, offline, err := runner.expectedHosts(context.Background(), started.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].id != "online" {
		t.Fatalf("expected = %#v", list)
	}
	if len(offline) != 1 || offline[0].ID != "gone" || offline[0].Name != "window-10-home" || offline[0].LastHeartbeatAt == nil {
		t.Fatalf("offline = %#v", offline)
	}
	if got := offline[0].OfflineSeconds; got != int64((3*time.Hour+time.Minute)/time.Second) {
		t.Fatalf("offline for %d s", got)
	}

	report := runner.Run(context.Background())
	if !strings.Contains(report.Summary, "1 already offline before the upgrade (not checked): window-10-home") || len(report.Offline) != 1 {
		t.Fatalf("summary = %q", report.Summary)
	}
}
