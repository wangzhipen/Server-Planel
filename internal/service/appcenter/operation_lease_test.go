package appcenter

import (
	"context"
	"errors"
	"testing"

	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
)

func TestAcquireOperationUsesSharedDurableLease(t *testing.T) {
	instances := coreapp.NewMemoryInstanceRepository()
	first := NewService(coreapp.NewOfficialTemplateRepository(), instances, nil, nil, nil, nil, nil)
	second := NewService(coreapp.NewOfficialTemplateRepository(), instances, nil, nil, nil, nil, nil)
	release, err := first.acquireOperation(context.Background(), "instance-1", "upgrade")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.acquireOperation(context.Background(), "instance-1", "rollback"); !errors.Is(err, coreapp.ErrConflict) {
		t.Fatalf("concurrent operation err=%v, want conflict", err)
	}
	release()
	if releaseAgain, err := second.acquireOperation(context.Background(), "instance-1", "rollback"); err != nil {
		t.Fatal(err)
	} else {
		releaseAgain()
	}
}
