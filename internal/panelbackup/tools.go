package panelbackup

import (
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/postgres"
)

// restoreToolDirs are searched in the order panel-restore.sh uses: the
// panel's own PostgreSQL first, newest version first, then the distribution
// packages, then PATH.
var restoreToolDirs = []string{"/opt/server-panel/deps/postgresql/*/bin", "/usr/pgsql-*/bin", "/usr/lib/postgresql/*/bin"}

// RestoreTools finds pg_restore and psql the way panel-restore.sh does, so a
// trial restore inside the panel uses the same client as one from the shell.
// Empty fields fall back to PATH when the restore runs.
func RestoreTools() postgres.RestoreOptions {
	var dirs []string
	for _, pattern := range restoreToolDirs {
		matches, _ := filepath.Glob(pattern)
		dirs = append(dirs, matches...)
	}
	sort.SliceStable(dirs, func(i, j int) bool { return versionAfter(dirs[i], dirs[j]) })
	for _, dir := range dirs {
		restore, psql := filepath.Join(dir, "pg_restore"), filepath.Join(dir, "psql")
		if _, err := exec.LookPath(restore); err != nil {
			continue
		}
		if _, err := exec.LookPath(psql); err != nil {
			continue
		}
		return postgres.RestoreOptions{PGRestoreExecutable: restore, PSQLExecutable: psql}
	}
	return postgres.RestoreOptions{}
}

// versionAfter orders directories like `sort -V -r`: by the numbers in them.
func versionAfter(a, b string) bool {
	na, nb := numbers(a), numbers(b)
	for i := 0; i < len(na) && i < len(nb); i++ {
		if na[i] != nb[i] {
			return na[i] > nb[i]
		}
	}
	if len(na) != len(nb) {
		return len(na) > len(nb)
	}
	return a > b
}

func numbers(value string) []int {
	var out []int
	for _, field := range strings.FieldsFunc(value, func(r rune) bool { return r < '0' || r > '9' }) {
		if n, err := strconv.Atoi(field); err == nil {
			out = append(out, n)
		}
	}
	return out
}
