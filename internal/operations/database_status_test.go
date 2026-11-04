package operations

import (
	"os/exec"
	"strings"
	"testing"
)

func TestDatabaseStatusDiscoversVersionedUnitWithoutInventingStoppedService(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh unavailable")
	}
	fixture := `systemctl() {
 case "$1" in
 list-unit-files) printf 'postgresql-16.service enabled\n';;
 show) case "$2" in postgresql-16.service) echo loaded;; *) echo not-found;; esac;;
 is-active) echo active;;
 esac
}; pgrep() { return 1; };
`
	out, err := exec.Command(shell, "-c", fixture+databaseServiceStatusScript).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(string(out), "service postgresql-16 active") || !strings.Contains(string(out), "service postgresql unknown") {
		t.Fatalf("bad status evidence: %s", out)
	}
}
