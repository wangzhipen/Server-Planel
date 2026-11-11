package audit

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func chainService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	db, err := migration.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	service := NewService(NewSQLiteStore(db.Database()))
	service.SetChainKey(ChainKey(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))))
	return service, db.Database()
}

func recordN(t *testing.T, service *Service, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if err := service.Record(context.Background(), Event{UserID: "u1", Username: "alice", Role: "admin", Action: fmt.Sprintf("host.update.%d", i), HostID: "h1", Target: "web-1", Outcome: "success", Message: "changed"}); err != nil {
			t.Fatal(err)
		}
	}
}

func verify(t *testing.T, service *Service) Verification {
	t.Helper()
	result, err := service.Verify(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestIntactChainVerifies(t *testing.T) {
	service, _ := chainService(t)
	if result := verify(t, service); !result.Intact || result.Checked != 0 {
		t.Fatalf("empty chain: %+v", result)
	}
	recordN(t, service, 5)
	if result := verify(t, service); !result.Intact || result.Checked != 5 || result.FirstSeq != 1 || result.LastSeq != 5 {
		t.Fatalf("chain: %+v", result)
	}
}

func TestTamperingBreaksTheChain(t *testing.T) {
	for name, tamper := range map[string]struct {
		statement string
		brokenAt  int64
		reason    string
	}{
		"edit a message":     {"UPDATE audit_events SET message='nothing happened' WHERE chain_seq=3", 3, "changed"},
		"change the outcome": {"UPDATE audit_events SET outcome='failed' WHERE chain_seq=2", 2, "changed"},
		"backdate a record":  {"UPDATE audit_events SET created_at='2020-01-01T00:00:00Z' WHERE chain_seq=4", 4, "changed"},
		"delete a record":    {"DELETE FROM audit_events WHERE chain_seq=3", 3, "missing"},
		"delete the newest":  {"DELETE FROM audit_events WHERE chain_seq=5", 5, "head"},
		"relink a record":    {"UPDATE audit_events SET prev_hash='00' WHERE chain_seq=4", 4, "link"},
		"move the head":      {"UPDATE audit_chain SET seq=4", 6, "head"},
		"move the anchor":    {"UPDATE audit_chain SET pruned_seq=1", 2, "link"},
	} {
		t.Run(name, func(t *testing.T) {
			service, db := chainService(t)
			recordN(t, service, 5)
			if _, err := db.Exec(tamper.statement); err != nil {
				t.Fatal(err)
			}
			result := verify(t, service)
			if result.Intact || result.BrokenAt != tamper.brokenAt || !strings.Contains(result.Reason, tamper.reason) {
				t.Fatalf("%s: %+v", name, result)
			}
		})
	}
}

// Someone who can write the database but lacks the panel's key can rebuild
// every hash, but not with the right key.
func TestARebuiltChainWithoutTheKeyFails(t *testing.T) {
	service, db := chainService(t)
	recordN(t, service, 3)
	if _, err := db.Exec("UPDATE audit_events SET message='nothing happened' WHERE chain_seq=2"); err != nil {
		t.Fatal(err)
	}
	forger := NewService(NewSQLiteStore(db))
	rows, err := db.Query("SELECT id FROM audit_events ORDER BY chain_seq")
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	previous := ""
	for seq, id := range ids {
		var event Event
		var created string
		if err := db.QueryRow("SELECT id,user_id,username,role,action,COALESCE(host_id,''),target,outcome,message,created_at FROM audit_events WHERE id=?", id).Scan(&event.ID, &event.UserID, &event.Username, &event.Role, &event.Action, &event.HostID, &event.Target, &event.Outcome, &event.Message, &created); err != nil {
			t.Fatal(err)
		}
		event.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		hash := chainHash(nil, int64(seq+1), previous, event)
		if _, err := db.Exec("UPDATE audit_events SET prev_hash=?, row_hash=? WHERE id=?", previous, hash, id); err != nil {
			t.Fatal(err)
		}
		previous = hash
	}
	if _, err := db.Exec("UPDATE audit_chain SET hash=?", previous); err != nil {
		t.Fatal(err)
	}
	if result := verify(t, forger); !result.Intact {
		t.Fatalf("an unkeyed rebuild should verify without the key: %+v", result)
	}
	if result := verify(t, service); result.Intact || result.BrokenAt != 1 {
		t.Fatalf("a rebuild without the key must fail with it: %+v", result)
	}
}

func TestRetentionMovesTheAnchor(t *testing.T) {
	service, db := chainService(t)
	recordN(t, service, 6)
	if _, err := db.Exec("UPDATE audit_events SET created_at='2020-01-01T00:00:00Z' WHERE chain_seq <= 3"); err != nil {
		t.Fatal(err)
	}
	// The backdated records no longer match their hashes; retention removes
	// exactly them, and what stays verifies from the new anchor.
	report, err := service.Prune(context.Background(), 24*time.Hour, 100, false)
	if err != nil || report.Deleted != 3 {
		t.Fatalf("prune: %+v %v", report, err)
	}
	if result := verify(t, service); !result.Intact || result.FirstSeq != 4 || result.Checked != 3 {
		t.Fatalf("after retention: %+v", result)
	}
	recordN(t, service, 1)
	if result := verify(t, service); !result.Intact || result.LastSeq != 7 {
		t.Fatalf("after a new record: %+v", result)
	}
}

func TestConcurrentRecordsKeepOneChain(t *testing.T) {
	service, _ := chainService(t)
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recordN(t, service, 1)
		}()
	}
	wg.Wait()
	if result := verify(t, service); !result.Intact || result.Checked != 40 {
		t.Fatalf("concurrent: %+v", result)
	}
}

func TestRecordsFromBeforeTheChainAreCounted(t *testing.T) {
	service, db := chainService(t)
	if _, err := db.Exec(`INSERT INTO audit_events (id,user_id,username,role,action,target,outcome,message,created_at) VALUES ('old-1','u1','alice','admin','login','','success','','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	recordN(t, service, 2)
	if result := verify(t, service); !result.Intact || result.Unchained != 1 || result.Checked != 2 {
		t.Fatalf("legacy: %+v", result)
	}
}
