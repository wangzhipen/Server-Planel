package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// panel-backup.sh picks the newest pg_dump by version. Sorting whole paths
// put an Ubuntu 22.04 client (/usr/lib/postgresql/14) ahead of the wrapper for
// the panel's PostgreSQL 16 container, and every backup failed with a server
// version mismatch.
func TestPanelBackupPicksNewestPgDump(t *testing.T) {
	data, err := os.ReadFile("panel-backup.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	start := strings.Index(script, "PG_BIN=\"\"\n")
	end := strings.Index(script, "PG_DUMP=${PG_BIN:+")
	if start < 0 || end < start {
		t.Fatal("pg_dump selection block not found in panel-backup.sh")
	}
	root := t.TempDir()
	for _, dir := range []string{"opt/server-panel/deps/postgresql/16/bin", "usr/lib/postgresql/14/bin", "usr/lib/postgresql/9.6/bin", "usr/pgsql-15/bin"} {
		path := filepath.Join(root, dir)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "pg_dump"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	block := script[start:end]
	// The shell sees Git Bash paths on Windows (/c/Users/...).
	shellRoot := filepath.ToSlash(root)
	if runtime.GOOS == "windows" && len(shellRoot) > 2 && shellRoot[1] == ':' {
		shellRoot = "/" + strings.ToLower(shellRoot[:1]) + shellRoot[2:]
	}
	for _, prefix := range []string{"/opt/server-panel/", "/usr/pgsql-", "/usr/lib/postgresql/"} {
		block = strings.ReplaceAll(block, prefix, shellRoot+prefix)
	}
	output, err := exec.Command("sh", "-c", block+"printf '%s' \"$PG_BIN\"\n").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	if want := shellRoot + "/opt/server-panel/deps/postgresql/16/bin"; string(output) != want {
		t.Fatalf("picked %q, want %q", output, want)
	}
}
