package backupcenter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type backupHostAccess struct{ allowed string }

func (a backupHostAccess) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	if id != a.allowed {
		return hosts.Host{}, hosts.ErrDenied
	}
	return hosts.Host{ID: id, Enabled: true}, nil
}

type databaseExecutorFake struct {
	backupCalls  int
	restoreCalls int
	verifyCalls  int
}

type applicationExecutorFake struct {
	backupCalls  int
	restoreCalls int
	verifyCalls  int
}

func (f *applicationExecutorFake) Preflight(context.Context, hosts.User, Source) (map[string]string, error) {
	return map[string]string{"detail": "application fixture"}, nil
}

func (f *applicationExecutorFake) Backup(_ context.Context, _ hosts.User, source Source, destination string) (ApplicationBackupResult, error) {
	f.backupCalls++
	root := filepath.Dir(destination) + "-app-source"
	if err := os.MkdirAll(root, 0700); err != nil {
		return ApplicationBackupResult{}, err
	}
	defer os.RemoveAll(root)
	if err := os.WriteFile(filepath.Join(root, "state"), []byte("fixture"), 0600); err != nil {
		return ApplicationBackupResult{}, err
	}
	_, _, err := buildArchive(sourceForManifest(source), root, destination)
	if err != nil {
		return ApplicationBackupResult{}, err
	}
	checksum, size, err := sha256File(destination)
	return ApplicationBackupResult{Checksum: checksum, Size: size, Format: "zip"}, err
}

func (f *applicationExecutorFake) Restore(context.Context, hosts.User, Source, string) error {
	f.restoreCalls++
	return nil
}

func (f *applicationExecutorFake) VerifyRestore(context.Context, hosts.User, Source) error {
	f.verifyCalls++
	return nil
}

func (f *databaseExecutorFake) Preflight(context.Context, hosts.User, Source) (map[string]string, error) {
	return map[string]string{"engine": "PASS"}, nil
}

func (f *databaseExecutorFake) Backup(_ context.Context, _ hosts.User, _ Source, destination string) (DatabaseBackupResult, error) {
	f.backupCalls++
	data := []byte("CREATE TABLE v88_fixture (value TEXT);\nINSERT INTO v88_fixture VALUES ('ok');\n")
	if err := os.WriteFile(destination, data, 0600); err != nil {
		return DatabaseBackupResult{}, err
	}
	digest := sha256.Sum256(data)
	return DatabaseBackupResult{Size: int64(len(data)), Checksum: hex.EncodeToString(digest[:]), Format: "sql", Metadata: map[string]string{"engine": "postgresql", "toolVersion": "fixture"}}, nil
}

func (f *databaseExecutorFake) Restore(context.Context, hosts.User, Source, string, string) error {
	f.restoreCalls++
	return nil
}

func (f *databaseExecutorFake) VerifyRestore(context.Context, hosts.User, Source, string) error {
	f.verifyCalls++
	return nil
}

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
	if err := repo.SavePolicy(context.Background(), policy); err != nil {
		t.Fatal(err)
	}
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

func TestDatabaseBackupAndRestoreUseTypedExecutor(t *testing.T) {
	root := t.TempDir()
	storage := filepath.Join(root, "storage")
	repository := NewMemoryRepository(storage)
	executor := &databaseExecutorFake{}
	service := NewService(repository, storage, []string{root}, nil)
	service.DatabaseExecutor = executor
	actor := hosts.User{ID: "admin", Role: "admin"}
	source := Source{ID: "database-source", Kind: SourceDatabase, Name: "PostgreSQL fixture", HostID: "host-1", Engine: "postgresql", Port: 5432, Database: "app", CredentialID: "db-credential"}

	plan, err := service.PlanBackup(context.Background(), PreflightRequest{Source: source, StorageID: "local"})
	if err != nil || !plan.CanExecute || plan.Status == PreflightBlocked {
		t.Fatalf("database plan = %#v err=%v", plan, err)
	}
	artifact, _, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: source, PlanID: plan.ID, StorageID: "local", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Format != "sql" || artifact.Metadata["toolVersion"] != "fixture" || executor.backupCalls != 1 {
		t.Fatalf("database artifact=%#v executor=%#v", artifact, executor)
	}
	if _, _, err := service.VerifyArtifact(context.Background(), actor, artifact.ID); err != nil {
		t.Fatal(err)
	}
	restorePlan, err := service.RestorePlanWithTarget(context.Background(), actor, artifact.ID, "", "app_restore")
	if err != nil || !restorePlan.CanExecute || restorePlan.TargetDatabase != "app_restore" {
		t.Fatalf("database restore plan = %#v err=%v", restorePlan, err)
	}
	job, _, err := service.ExecuteRestore(context.Background(), actor, artifact.ID, RestoreRequest{TargetDatabase: "app_restore", Confirm: true, IdempotencyKey: "restore-1"})
	if err != nil {
		t.Fatal(err)
	}
	if job.State != RestoreSucceeded || job.TargetDatabase != "app_restore" || executor.restoreCalls != 1 || executor.verifyCalls != 1 {
		t.Fatalf("database restore job=%#v executor=%#v", job, executor)
	}
	safety, err := service.GetArtifact(context.Background(), job.SafetyArtifactID)
	if err != nil || safety.Source.Database != "app_restore" {
		t.Fatalf("safety backup captured source instead of actual restore target: %#v err=%v", safety.Source, err)
	}

}

func TestApplicationRestoreUsesSafetyArtifactAndTypedExecutor(t *testing.T) {
	root := t.TempDir()
	storage := filepath.Join(root, "storage")
	repository := NewMemoryRepository(storage)
	executor := &applicationExecutorFake{}
	service := NewService(repository, storage, []string{root}, nil)
	service.ApplicationExecutor = executor
	actor := hosts.User{ID: "admin", Role: "admin"}
	source := Source{ID: "application-source", Kind: SourceApplication, Name: "Nginx", HostID: "host-1", ApplicationInstanceID: "app-1"}
	plan, err := service.PlanBackup(context.Background(), PreflightRequest{Source: source, StorageID: "local"})
	if err != nil || !plan.CanExecute {
		t.Fatalf("application plan=%#v err=%v", plan, err)
	}
	artifact, _, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: source, PlanID: plan.ID, StorageID: "local", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.VerifyArtifact(context.Background(), actor, artifact.ID); err != nil {
		t.Fatal(err)
	}
	restorePlan, err := service.RestorePlan(context.Background(), actor, artifact.ID, "")
	if err != nil || !restorePlan.CanExecute {
		t.Fatalf("application restore plan=%#v err=%v", restorePlan, err)
	}
	job, _, err := service.ExecuteRestore(context.Background(), actor, artifact.ID, RestoreRequest{Confirm: true, IdempotencyKey: "app-restore-1"})
	if err != nil {
		t.Fatal(err)
	}
	if job.State != RestoreSucceeded || job.SafetyArtifactID == "" || executor.backupCalls != 2 || executor.restoreCalls != 1 || executor.verifyCalls != 1 {
		t.Fatalf("application restore job=%#v executor=%#v", job, executor)
	}
	// BK-01: the safety backup names its restore, expires in 7 days and the
	// sweep removes it once it has, never the person's own backup.
	safety, err := repository.GetArtifact(context.Background(), job.SafetyArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if safety.Metadata[metaRestoreSafety] != job.ID || safety.ExpiresAt == nil || safety.ExpiresAt.Sub(safety.CreatedAt) < 6*24*time.Hour {
		t.Fatalf("safety backup not marked: %#v", safety)
	}
	if err := service.PruneRestoreSafety(context.Background(), actor, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetArtifact(context.Background(), safety.ID); err != nil {
		t.Fatalf("safety backup removed before it expired: %v", err)
	}
	safetySweeps.Delete(service)
	if err := service.PruneRestoreSafety(context.Background(), actor, safety.ExpiresAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetArtifact(context.Background(), safety.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired safety backup kept: %v", err)
	}
	if _, err := repository.GetArtifact(context.Background(), artifact.ID); err != nil {
		t.Fatalf("own backup removed: %v", err)
	}
}

func TestBackupResourcesRequireCurrentHostAuthorization(t *testing.T) {
	root := t.TempDir()
	repository := NewMemoryRepository(filepath.Join(root, "storage"))
	service := NewService(repository, filepath.Join(root, "storage"), []string{root}, nil)
	service.SetHostAccess(backupHostAccess{allowed: "host-1"})
	item := Artifact{ID: "artifact-host-2", Name: "remote", Source: Source{ID: "source-2", Kind: SourceDatabase, Name: "db", HostID: "host-2", Engine: "postgresql", Database: "panel"}, HostID: "host-2", StorageID: "local", State: ArtifactSucceeded, Verification: VerificationVerified, CreatedAt: time.Now().UTC()}
	if err := repository.SaveArtifact(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	member := hosts.User{ID: "member-1", Role: "member"}
	if _, err := service.GetArtifactForActor(context.Background(), member, item.ID); !errors.Is(err, ErrRestoreNotAllowed) {
		t.Fatalf("unauthorized artifact read error = %v", err)
	}
	visible, err := service.ListArtifactsForActor(context.Background(), member, ArtifactFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(visible) != 0 {
		t.Fatalf("unauthorized artifact list = %#v", visible)
	}
	status, _, err := service.PreflightAs(context.Background(), member, PreflightRequest{Source: item.Source, StorageID: "local"})
	if status != PreflightBlocked || !errors.Is(err, ErrRestoreNotAllowed) {
		t.Fatalf("unauthorized preflight status=%v err=%v", status, err)
	}
}

// An unlimited listing (Limit < 0, used by the overview and storage pages)
// panicked for members by allocating max-int capacity (inspection B1-01).
func TestMemberUnlimitedArtifactListDoesNotPanic(t *testing.T) {
	root := t.TempDir()
	repository := NewMemoryRepository(filepath.Join(root, "storage"))
	service := NewService(repository, filepath.Join(root, "storage"), []string{root}, nil)
	service.SetHostAccess(backupHostAccess{allowed: "host-1"})
	item := Artifact{ID: "artifact-host-1", Name: "mine", Source: Source{ID: "source-1", Kind: SourceDatabase, Name: "db", HostID: "host-1", Engine: "postgresql", Database: "panel"}, HostID: "host-1", StorageID: "local", State: ArtifactSucceeded, Verification: VerificationVerified, CreatedAt: time.Now().UTC()}
	if err := repository.SaveArtifact(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	visible, err := service.ListArtifactsForActor(context.Background(), hosts.User{ID: "member-1", Role: "member"}, ArtifactFilter{Limit: -1})
	if err != nil || len(visible) != 1 {
		t.Fatalf("visible = %d, %v", len(visible), err)
	}
}
