package backupcenter

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestOffsiteInspectionAndDeletionClaimsSurviveDatabaseReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "offsite.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE v88_backup_offsite_copies (id TEXT PRIMARY KEY,target_id TEXT,kind TEXT,ref TEXT,name TEXT,remote_key TEXT,size INTEGER,encrypted BOOLEAN,state TEXT,attempts INTEGER,error TEXT,created_at DATETIME,updated_at DATETIME,uploaded_at DATETIME,next_attempt_at DATETIME)`)
	if err != nil {
		t.Fatal(err)
	}
	store := NewPostgresOffsiteStore(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	old := OffsiteCopy{ID: "persisted", TargetID: "target", State: CopyUploaded, RemoteKey: "key", Size: 12, UpdatedAt: now.Add(-time.Hour), CreatedAt: now.Add(-time.Hour), UploadedAt: &now}
	if err = store.SaveCopy(ctx, old); err != nil {
		t.Fatal(err)
	}
	claim := old
	expiry := now.Add(time.Minute)
	claim.UpdatedAt, claim.NextAttemptAt = now, &expiry
	if ok, err := store.SwapCopy(ctx, old, claim); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store = NewPostgresOffsiteStore(db)
	items, err := store.ListCopies(ctx, "target")
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	current := items[0]
	stolen := current
	stolen.State, stolen.UpdatedAt = CopyDeleting, now.Add(time.Second)
	if ok, err := store.SwapCopy(ctx, current, stolen); ok || err != nil {
		t.Fatal("live verification lease was stolen", ok, err)
	}
	complete := current
	complete.UpdatedAt, complete.NextAttemptAt = now.Add(time.Second), nil
	if ok, err := store.SwapCopy(ctx, current, complete); !ok || err != nil {
		t.Fatal(ok, err)
	}
	deleting := complete
	deleting.State, deleting.UpdatedAt, deleting.NextAttemptAt = CopyDeleting, now.Add(2*time.Second), &expiry
	if ok, err := store.SwapCopy(ctx, old, deleting); ok || err != nil {
		t.Fatal("old snapshot claimed deletion", ok, err)
	}
	if ok, err := store.SwapCopy(ctx, complete, deleting); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := store.DeleteCopyIf(ctx, complete); ok || err != nil {
		t.Fatal("obsolete cleanup removed an owned claim", ok, err)
	}
	if ok, err := store.DeleteCopyIf(ctx, deleting); !ok || err != nil {
		t.Fatal(ok, err)
	}
}
