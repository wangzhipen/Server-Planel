package backupcenter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestBackupArchiveRoundTripAndChecksum(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	storage := filepath.Join(root, "storage")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(source, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "config.txt"), []byte("safe-content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "nested", "child.txt"), []byte("nested-content"), 0600); err != nil {
		t.Fatal(err)
	}
	repo := NewMemoryRepository(storage)
	service := NewService(repo, storage, []string{root}, nil)
	backupSource := Source{ID: "files-1", Kind: SourceFiles, Name: "应用文件", Path: source}
	item, _, err := service.CreateBackup(context.Background(), hosts.User{ID: "admin", Role: "admin"}, CreateRequest{Source: backupSource, PlanID: testPlanID(t, service, backupSource, ""), Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if item.Checksum == "" || item.Format != "zip" || item.State != ArtifactSucceeded {
		t.Fatalf("artifact = %#v", item)
	}
	verified, _, err := service.VerifyArtifact(context.Background(), hosts.User{ID: "admin", Role: "admin"}, item.ID)
	if err != nil || verified.Verification != VerificationVerified {
		t.Fatalf("verification = %#v err=%v", verified, err)
	}
	target := filepath.Join(root, "restored")
	plan, err := service.RestorePlan(context.Background(), hosts.User{ID: "admin", Role: "admin"}, item.ID, target)
	if err != nil || !plan.CanExecute {
		t.Fatalf("plan = %#v err=%v", plan, err)
	}
	if _, _, err = service.ExecuteRestore(context.Background(), hosts.User{ID: "admin", Role: "admin"}, item.ID, RestoreRequest{TargetPath: target, Confirm: true}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(target, "config.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "safe-content" {
		t.Fatalf("restored content = %q", data)
	}
	nested, err := os.ReadFile(filepath.Join(target, "nested", "child.txt"))
	if err != nil || string(nested) != "nested-content" {
		t.Fatalf("nested restored content = %q err=%v", nested, err)
	}
	restored, err := service.GetArtifact(context.Background(), item.ID)
	if err != nil || restored.Locked {
		t.Fatalf("artifact lock was not released: %#v err=%v", restored, err)
	}
}

func TestBackupRejectsTraversalAndSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := canonicalExistingPath(filepath.Join(root, "..", filepath.Base(outside)), []string{root}); err == nil {
		t.Fatal("traversal path accepted")
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(outsideFile, link); err == nil {
		if _, err = canonicalExistingPath(link, []string{root}); err == nil {
			t.Fatal("symlink escape accepted")
		}
	}
	archive := filepath.Join(root, "unsafe.zip")
	manifest := archiveManifest{Version: manifestVersion, Source: Source{Kind: SourceFiles, Name: "unsafe"}}
	_ = manifest
	if err := verifyArchive(archive, hex.EncodeToString(sha256.New().Sum(nil))); err == nil {
		t.Fatal("missing archive accepted")
	}
}

func TestRestorePlanRejectsSymlinkTarget(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	storage := filepath.Join(root, "storage")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "file"), []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	service := NewService(NewMemoryRepository(storage), storage, []string{root}, nil)
	backupSource := Source{Kind: SourceFiles, Name: "files", Path: source}
	item, _, err := service.CreateBackup(context.Background(), hosts.User{ID: "admin", Role: "admin"}, CreateRequest{Source: backupSource, PlanID: testPlanID(t, service, backupSource, ""), Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.Symlink(outside, target); err != nil {
		t.Skip("symbolic links are unavailable in this environment")
	}
	if _, err := service.RestorePlan(context.Background(), hosts.User{ID: "admin", Role: "admin"}, item.ID, target); err == nil {
		t.Fatal("symlink restore target accepted")
	}
}

func TestVerifyArtifactRejectsManifestTampering(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	storage := filepath.Join(root, "storage")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "file"), []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	service := NewService(NewMemoryRepository(storage), storage, []string{root}, nil)
	actor := hosts.User{ID: "admin", Role: "admin"}
	backupSource := Source{Kind: SourceFiles, Name: "files", Path: source}
	item, _, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: backupSource, PlanID: testPlanID(t, service, backupSource, ""), Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(item.Path, os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteAt([]byte("x"), 0); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if _, _, err = service.VerifyArtifact(context.Background(), actor, item.ID); !errors.Is(err, ErrChecksum) {
		t.Fatalf("tampered artifact error = %v", err)
	}
}
