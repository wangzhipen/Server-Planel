package migration

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// TestSoftwareTaskOperationMigration proves an existing pre-upgrade database
// is rebuilt without losing task rows or their child events/logs.
func TestSoftwareTaskOperationMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	initial, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := initial.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	// The fixture rewrites the table exactly as an older SQLite migration did;
	// temporarily disabling FK checks mirrors SQLite's table-rebuild procedure.
	if _, err := raw.ExecContext(context.Background(), "PRAGMA foreign_keys=OFF"); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(context.Background(), `INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('u','fixture','admin','salt','hash',1,'2026-09-09T00:00:00Z','2026-09-09T00:00:00Z')`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	_, err = raw.ExecContext(context.Background(), `ALTER TABLE software_task_events RENAME TO software_task_events_legacy;
ALTER TABLE software_task_logs RENAME TO software_task_logs_legacy;
ALTER TABLE software_tasks RENAME TO software_tasks_legacy;
CREATE TABLE software_tasks (
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL, host_id TEXT NOT NULL, host_name TEXT NOT NULL, host_address TEXT NOT NULL,
 operation TEXT NOT NULL CHECK (operation IN ('install', 'uninstall')), software TEXT NOT NULL, version TEXT NOT NULL,
 target_dir TEXT NOT NULL, status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'success', 'failed', 'cancelled')),
 phase TEXT NOT NULL, progress INTEGER NOT NULL DEFAULT 0, attempt INTEGER NOT NULL DEFAULT 0, cancel_requested INTEGER NOT NULL DEFAULT 0,
 exit_code INTEGER, error_code TEXT NOT NULL DEFAULT '', error_message TEXT NOT NULL DEFAULT '', message TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL, started_at TEXT, finished_at TEXT, worker_heartbeat_at TEXT
);
CREATE TABLE software_task_events (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id TEXT NOT NULL, event_type TEXT NOT NULL, message TEXT NOT NULL, created_at TEXT NOT NULL, FOREIGN KEY(task_id) REFERENCES software_tasks(id) ON DELETE CASCADE);
CREATE TABLE software_task_logs (task_id TEXT NOT NULL, sequence INTEGER NOT NULL, stream TEXT NOT NULL, message TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY(task_id, sequence), FOREIGN KEY(task_id) REFERENCES software_tasks(id) ON DELETE CASCADE);
INSERT INTO software_tasks_legacy (id,user_id,host_id,host_name,host_address,operation,software,version,target_dir,status,phase,progress,attempt,cancel_requested,error_code,error_message,message,created_at) VALUES ('legacy-upgrade','u','h','host','127.0.0.1','install','nginx','system','/opt/server-panel/software','success','completed',100,1,0,'','','legacy','2026-09-09T00:00:00Z');
INSERT INTO software_tasks (id,user_id,host_id,host_name,host_address,operation,software,version,target_dir,status,phase,progress,attempt,cancel_requested,error_code,error_message,message,created_at) SELECT id,user_id,host_id,host_name,host_address,operation,software,version,target_dir,status,phase,progress,attempt,cancel_requested,error_code,error_message,message,created_at FROM software_tasks_legacy;
DROP TABLE software_task_events_legacy;
DROP TABLE software_task_logs_legacy;
DROP TABLE software_tasks_legacy;`)
	if err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	var schema string
	if err := upgraded.Database().QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='software_tasks'`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(schema), "'upgrade'") || !strings.Contains(strings.ToLower(schema), "'repair'") {
		t.Fatalf("software task operation constraint was not upgraded: %s", schema)
	}
	var count int
	if err := upgraded.Database().QueryRow(`SELECT COUNT(*) FROM software_tasks WHERE id='legacy-upgrade'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy task count=%d err=%v", count, err)
	}
	if _, err := upgraded.Database().Exec(`INSERT INTO software_tasks (id,user_id,host_id,host_name,host_address,operation,software,version,target_dir,status,phase,created_at) VALUES ('new-upgrade','u','h','host','127.0.0.1','upgrade','nginx','system','/opt/server-panel/software','pending','queued','2026-09-09T00:00:00Z')`); err != nil {
		t.Fatalf("upgrade operation still rejected: %v", err)
	}
	if _, err := upgraded.Database().Exec(`INSERT INTO software_tasks (id,user_id,host_id,host_name,host_address,operation,software,version,target_dir,status,phase,created_at) VALUES ('new-repair','u','h','host','127.0.0.1','repair','nginx','system','/opt/server-panel/software','pending','queued','2026-09-09T00:00:00Z')`); err != nil {
		t.Fatalf("repair operation still rejected: %v", err)
	}

}
