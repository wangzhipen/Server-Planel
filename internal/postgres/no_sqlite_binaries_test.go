package postgres

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestProductionControlPlaneBinariesDoNotLinkSQLite guarantees that the main
// panel binary and administrative CLIs stay purely on PostgreSQL; only the
// dedicated panel-migrate tool may link modernc.org/sqlite for --source-sqlite.
func TestProductionControlPlaneBinariesDoNotLinkSQLite(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", ".."))
	cmd := exec.Command("go", "list", "-f", "{{.ImportPath}}: {{.Deps}}", "./cmd/panel", "./cmd/panel-admin", "./cmd/panelctl")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list failed: %v\n%s", err, out)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.Contains(line, "modernc.org/sqlite") {
			t.Fatalf("production binary unexpectedly links modernc.org/sqlite: %s", line)
		}
	}
}
