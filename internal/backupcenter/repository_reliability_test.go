package backupcenter

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func TestSQLiteReliabilityFieldsSurviveRestart(t *testing.T) {
	root := t.TempDir()
	database, err := migration.Open(filepath.Join(root, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	repository := NewSQLiteRepository(database.Database(), filepath.Join(root, "backups"))
	now := time.Date(2026, time.September, 1, 1, 2, 3, 0, time.UTC)
	backup := BackupJob{
		ID: "backup-reliability-fixture", UserID: "user-1", TaskID: "task-1", ArtifactID: "artifact-1",
		PlanID: "plan-1", StorageID: "local", Source: Source{Kind: SourceFiles, Name: "fixture", Path: root},
		State: ArtifactInterrupted, Phase: "verifying", Checkpoint: CheckpointBackupArchiveReady,
		LastSuccessfulCheckpoint: CheckpointBackupArchiveReady, Progress: 90, FailureStage: "verifying",
		FailureCategory: FailureTransient, Retryable: true, Attempt: 2, RetryOf: "backup-previous",
		Cancellable: false, IdempotencyKey: "backup-idempotency", CreatedAt: now, UpdatedAt: now,
	}
	if err := repository.SaveBackupJob(context.Background(), backup); err != nil {
		t.Fatal(err)
	}
	restoredBackup, err := repository.GetBackupJob(context.Background(), backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restoredBackup.State != backup.State || restoredBackup.Checkpoint != backup.Checkpoint || restoredBackup.Attempt != 2 || restoredBackup.RetryOf != backup.RetryOf || !restoredBackup.Retryable || restoredBackup.FailureCategory != FailureTransient {
		t.Fatalf("backup reliability fields were not persisted: %#v", restoredBackup)
	}

	restore := RestoreJob{
		ID: "restore-reliability-fixture", UserID: "user-1", ArtifactID: "artifact-1", SafetyArtifactID: "safety-1",
		TaskID: "restore-task-1", PlanID: "restore-plan-1", TargetPath: filepath.Join(root, "target"),
		TargetDatabase: "fixture_db", State: RestoreFailed, Phase: "failed", Checkpoint: CheckpointFilesRestored,
		LastSuccessfulCheckpoint: CheckpointFilesRestored, FailureStage: "restoring", FailureCategory: FailureTransient,
		Retryable: false, RollbackAvailable: true, RecoveryAction: RecoveryRollback, Attempt: 1,
		ManualInterventionRequired: false, Cancellable: false, Force: true, IdempotencyKey: "restore-idempotency",
		CreatedAt: now, UpdatedAt: now,
	}
	if err := repository.SaveRestoreJob(context.Background(), restore); err != nil {
		t.Fatal(err)
	}
	restoredRestore, err := repository.GetRestoreJob(context.Background(), restore.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restoredRestore.State != restore.State || restoredRestore.Checkpoint != restore.Checkpoint || restoredRestore.TargetDatabase != restore.TargetDatabase || restoredRestore.RecoveryAction != RecoveryRollback || !restoredRestore.RollbackAvailable || !restoredRestore.Force {
		t.Fatalf("restore reliability fields were not persisted: %#v", restoredRestore)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestArtifactLockRejectsWrongOwner(t *testing.T) {
	repository := NewMemoryRepository(t.TempDir())
	item := Artifact{ID: "locked-artifact", Name: "fixture", StorageID: "local", State: ArtifactSucceeded}
	if err := repository.SaveArtifact(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	locked, err := repository.TryLockArtifactOwned(context.Background(), item.ID, "task-a")
	if err != nil || !locked {
		t.Fatalf("lock acquisition = %v, %v", locked, err)
	}
	if err := repository.UnlockArtifactOwned(context.Background(), item.ID, "task-b"); err != ErrArtifactLocked {
		t.Fatalf("wrong owner unlock error = %v, want %v", err, ErrArtifactLocked)
	}
	if err := repository.UnlockArtifactOwned(context.Background(), item.ID, "task-a"); err != nil {
		t.Fatal(err)
	}
}
