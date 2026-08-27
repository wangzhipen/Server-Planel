package deployment

import (
	"path/filepath"
	"testing"
)

func TestComposeWorkspaceIsTaskScopedAndContained(t *testing.T) {
	workspace, composeFile, err := composeWorkspacePath("/opt/server-panel/compose", "task-123", "compose.yaml")
	if err != nil {
		t.Fatalf("composeWorkspacePath() error = %v", err)
	}
	wantWorkspace := filepath.ToSlash("/opt/server-panel/compose/deployments/task-123")
	wantCompose := filepath.ToSlash("/opt/server-panel/compose/deployments/task-123/compose.yaml")
	if workspace != wantWorkspace || composeFile != wantCompose {
		t.Fatalf("workspace=%q compose=%q, want %q and %q", workspace, composeFile, wantWorkspace, wantCompose)
	}
	for _, taskID := range []string{"../escape", "task/escape", "task\\escape", ""} {
		if _, _, err := composeWorkspacePath("/opt/server-panel/compose", taskID, "compose.yaml"); err == nil {
			t.Fatalf("task id %q escaped the deployment workspace", taskID)
		}
	}
}
