package software

import (
	"strings"
	"testing"
)

func TestDirectInventoryFallsBackToTarballBinaries(t *testing.T) {
	command, err := directInventoryCommand("mysql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(command, directInventoryAbsent) || strings.Count(command, directInventoryAbsent) != 1 {
		t.Fatal("the absent marker must stay the final, single fallback")
	}
	if !strings.Contains(command, "command -v 'mysqld'") || !strings.Contains(command, "/usr/local/*/bin/mysqld") {
		t.Fatalf("mysql inventory must probe tarball installs: %s", command)
	}
	plain, err := directInventoryCommand("git")
	if err != nil || strings.Contains(plain, "command -v 'git'") {
		t.Fatal("software without binary fallbacks keeps the package-only probe")
	}
}
