package postgres

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBootstrapPlanIsLeastPrivilegeAndRedacted(t *testing.T) {
	plan, err := NewBootstrapPlan(BootstrapOptions{Database: "server_panel", User: "panel_user"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Secret == "" || !strings.Contains(plan.DSN, plan.Secret) {
		t.Fatal("bootstrap secret missing from DSN")
	}
	for _, value := range plan.RedactedSummary() {
		if value == plan.Secret || value == plan.DSN {
			t.Fatal("secret leaked in summary")
		}
	}
	if _, err := NewBootstrapPlan(BootstrapOptions{Database: "panel;drop", User: "panel_user"}); err == nil {
		t.Fatal("unsafe identifier accepted")
	}
	if _, err := NewBootstrapPlan(BootstrapOptions{Database: "server_panel", User: "postgres"}); err != ErrSuperuserDenied {
		t.Fatalf("superuser err=%v", err)
	}
}

func TestWriteEnvironmentFileModeAndContent(t *testing.T) {
	plan, err := NewBootstrapPlan(BootstrapOptions{Database: "server_panel", User: "panel_user"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "panel.env")
	if err := WriteEnvironmentFile(path, plan); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "PANEL_DATABASE_URL=") || !strings.Contains(string(body), plan.DSN) {
		t.Fatal("env file missing DSN")
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatalf("env file mode=%o", info.Mode().Perm())
	}
}
