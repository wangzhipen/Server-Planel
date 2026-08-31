package backupcenter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func testPlanID(t *testing.T, service *Service, source Source, storageID string) string {
	t.Helper()
	plan, err := service.PlanBackup(context.Background(), PreflightRequest{Source: source, StorageID: storageID})
	if err != nil || !plan.CanExecute {
		t.Fatalf("backup plan = %#v err=%v", plan, err)
	}
	return plan.ID
}

func TestCreateBackupRequiresCurrentPlan(t *testing.T) {
	root := t.TempDir()
	sourcePath := filepath.Join(root, "source")
	storagePath := filepath.Join(root, "storage")
	if err := os.MkdirAll(sourcePath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourcePath, "file"), []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	service := NewService(NewMemoryRepository(storagePath), storagePath, []string{root}, nil)
	actor := hosts.User{ID: "admin", Role: "admin"}
	backupSource := Source{Kind: SourceFiles, Name: "files", Path: sourcePath}
	if _, _, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: backupSource, Confirm: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing plan error = %v", err)
	}
	planID := testPlanID(t, service, backupSource, "")
	if _, _, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: backupSource, PlanID: planID, Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: backupSource, PlanID: planID, Confirm: true}); !errors.Is(err, ErrPreflightBlocked) {
		t.Fatalf("reused plan error = %v", err)
	}
}

func TestRestorePlanDoesNotDefaultToOverwrite(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "a"), []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	service := NewService(NewMemoryRepository(filepath.Join(root, "store")), filepath.Join(root, "store"), []string{root}, nil)
	actor := hosts.User{ID: "admin", Role: "admin"}
	backupSource := Source{Kind: SourceFiles, Name: "files", Path: source}
	item, _, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: backupSource, PlanID: testPlanID(t, service, backupSource, ""), Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.VerifyArtifact(context.Background(), actor, item.ID); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "target")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	plan, err := service.RestorePlan(context.Background(), actor, item.ID, target)
	if err != nil {
		t.Fatal(err)
	}
	if plan.CanExecute || len(plan.Conflicts) == 0 {
		t.Fatalf("plan must be blocked by existing target: %#v", plan)
	}
	_, _, err = service.ExecuteRestore(context.Background(), actor, item.ID, RestoreRequest{TargetPath: target, Confirm: true})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("restore error = %v", err)
	}
}

func TestRunPolicyIsIdempotentAndAppliesRetention(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	storage := filepath.Join(root, "storage")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "config"), []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	repo := NewMemoryRepository(storage)
	service := NewService(repo, storage, []string{root}, nil)
	current := time.Date(2026, time.July, 1, 0, 5, 0, 0, time.UTC)
	service.Now = func() time.Time { return current }
	policy := Policy{ID: "policy-1", Name: "daily", Source: Source{Kind: SourceFiles, Name: "files", Path: source}, StorageID: "local", Schedule: "daily", RetentionCount: 10, MaxAgeDays: 1, Enabled: true}
	if _, _, created, err := service.RunPolicy(context.Background(), hosts.User{ID: "admin", Role: "admin"}, policy, current); err != nil || !created {
		t.Fatalf("first policy run created=%v err=%v", created, err)
	}
	if _, _, created, err := service.RunPolicy(context.Background(), hosts.User{ID: "admin", Role: "admin"}, policy, current.Add(time.Minute)); err != nil || created {
		t.Fatalf("same-period policy run created=%v err=%v", created, err)
	}
	current = current.AddDate(0, 0, 2)
	if err := os.WriteFile(filepath.Join(source, "config"), []byte("two"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, created, err := service.RunPolicy(context.Background(), hosts.User{ID: "admin", Role: "admin"}, policy, current); err != nil || !created {
		t.Fatalf("next-period policy run created=%v err=%v", created, err)
	}
	items, err := service.ListArtifacts(context.Background(), ArtifactFilter{Limit: 10})
	if err != nil || len(items) != 1 {
		t.Fatalf("retention artifacts=%d err=%v", len(items), err)
	}
}
