package transfer

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

// A row without a destination host (NULL) once made every panel start fail
// while reconciling leftover transfers.
func TestRepositoryReadsNullableColumns(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "transfer-null.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	db := migrations.Database()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = db.Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?)`, "u", "u", "admin", "salt", "hash", 1, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO transfer_tasks (id,user_id,source_type,source_host_id,source_path,destination_type,destination_host_id,destination_path,size,transferred,checksum,status,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, "t1", "u", "host", nil, "/a", "local", nil, "/b", 1, 0, "", "running", now, now); err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(db)
	items, err := repo.ListAll(context.Background())
	if err != nil || len(items) != 1 || items[0].DestinationHostID != "" {
		t.Fatalf("ListAll = %+v, %v", items, err)
	}
	if _, err := repo.Get(context.Background(), "t1"); err != nil {
		t.Fatal(err)
	}
	if list, err := repo.List(context.Background(), "u", ""); err != nil || len(list) != 1 {
		t.Fatalf("List = %+v, %v", list, err)
	}
}
