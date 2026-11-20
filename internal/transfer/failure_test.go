package transfer

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func TestFailureReasonAndRetry(t *testing.T) {
	helper := fmt.Errorf("destination Agent: restricted file helper is unavailable: connect: refused: %w", agenttunnel.ErrRelayInterrupted)
	if got := describeFailure(helper); got != "destination Agent: restricted file helper is unavailable: connect: refused" {
		t.Fatalf("reason %q", got)
	}
	if !retriable(helper) {
		t.Fatal("a busy file helper should be retried")
	}
	exists := fmt.Errorf("destination Agent: upload target already exists: %w", agenttunnel.ErrRelayInterrupted)
	if retriable(exists) {
		t.Fatal("an existing target cannot be fixed by a retry")
	}
	if got := describeFailure(agenttunnel.ErrRelayInterrupted); got == "" || got == agenttunnel.ErrRelayInterrupted.Error() {
		t.Fatalf("bare interruption reason %q", got)
	}
	if retriable(nil) || describeFailure(nil) != "" {
		t.Fatal("nil error")
	}
}

// B4-04: the reason is saved with the task (SQLite column last_error) and
// cleared when the transfer runs again.
func TestStopRecordsReasonAndResumeClearsIt(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "transfer-error.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewWithStore(testAuth{}, NewRepository(migrations.Database()))
	task, err := service.Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b", SourcePath: "/a", DestinationPath: "/b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Update(task.ID, Running, -1, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Stop(task.ID, Interrupted, "source Agent: download exceeds maximum size"); err != nil {
		t.Fatal(err)
	}
	stored, err := service.Get(context.Background(), task.ID)
	if err != nil || stored.Error != "source Agent: download exceeds maximum size" || stored.Status != Interrupted {
		t.Fatalf("stored %+v err %v", stored, err)
	}
	running, err := service.Update(task.ID, Running, -1, "")
	if err != nil || running.Error != "" {
		t.Fatalf("running %+v err %v", running, err)
	}
	if again, _ := service.Get(context.Background(), task.ID); again.Error != "" {
		t.Fatalf("reason kept after resume: %q", again.Error)
	}
}
