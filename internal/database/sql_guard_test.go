package database

import "testing"

func TestInspectSQLRisk(t *testing.T) {
	safe := InspectSQLRisk("SELECT * FROM users WHERE id = 1; UPDATE users SET active = 1 WHERE id = 2;")
	if !safe.Safe || safe.RequiresConfirm {
		t.Fatalf("expected safe SQL, got %+v", safe)
	}

	danger := InspectSQLRisk("DELETE FROM orders; UPDATE users SET role='admin'; DROP TABLE logs;")
	if danger.Safe || !danger.RequiresConfirm || danger.HighestSeverity != "high" || len(danger.Findings) != 3 {
		t.Fatalf("expected 3 high findings, got %+v", danger)
	}
}
