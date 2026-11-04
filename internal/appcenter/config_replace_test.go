package appcenter

import (
	"context"
	"database/sql"
	_ "modernc.org/sqlite"
	"testing"
)

func TestConfigReplacementRollsBackWholeSQLTransaction(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE app_instance_configs(instance_id TEXT,key TEXT,value_json TEXT,is_secret INTEGER,updated_at TEXT,PRIMARY KEY(instance_id,key));INSERT INTO app_instance_configs VALUES ('a','database','"original"',0,'');CREATE TRIGGER reject_bad BEFORE INSERT ON app_instance_configs WHEN NEW.key='bad' BEGIN SELECT RAISE(ABORT,'fixture write failure');END;`)
	if err != nil {
		t.Fatal(err)
	}
	writer := NewSQLiteInstanceRepository(db).(ConfigurationReplacer)
	if err := writer.ReplaceConfig(context.Background(), "a", AppConfiguration{Values: map[string]any{"database": "replacement", "bad": "x"}}); err == nil {
		t.Fatal("fixture did not fail")
	}
	var value string
	if err := db.QueryRow("SELECT value_json FROM app_instance_configs WHERE instance_id='a' AND key='database'").Scan(&value); err != nil || value != `"original"` {
		t.Fatal("partial configuration survived failed transaction")
	}
}
