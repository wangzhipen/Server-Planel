package database

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// clientSearchDirs are where database clients live when the server came from
// an upstream tarball or a hosting panel (for example BaoTa) rather than the
// distribution packages, so the client is not on PATH. Globs are allowed.
var clientSearchDirs = []string{
	"/usr/local/mysql/bin", "/usr/local/mysql-*/bin", "/usr/local/mariadb/bin", "/usr/local/mariadb-*/bin",
	"/www/server/mysql/bin", "/opt/server-panel/software/mysql*/bin", "/opt/server-panel/software/mariadb*/bin",
	"/usr/local/pgsql/bin", "/www/server/pgsql/bin", "/usr/pgsql-*/bin", "/opt/server-panel/deps/postgresql/*/bin",
}

// clientNames lists interchangeable programs for a tool, preferred first:
// MariaDB 5.5/10.x ship only "mysql", newer MariaDB may ship only "mariadb".
func clientNames(name string) []string {
	switch name {
	case "mariadb":
		return []string{"mariadb", "mysql"}
	case "mysql":
		return []string{"mysql", "mariadb"}
	case "mariadb-dump":
		return []string{"mariadb-dump", "mysqldump"}
	case "mysqldump":
		return []string{"mysqldump", "mariadb-dump"}
	}
	return []string{name}
}

// LocateClient returns the path of the first available program for name, on
// PATH or in the usual install directories, or name itself when none exists
// so the caller reports the usual "not found" error.
func LocateClient(name string) string {
	names := clientNames(name)
	for _, candidate := range names {
		if path, err := exec.LookPath(candidate); err == nil {
			return path
		}
	}
	for _, dir := range clientSearchDirs {
		matches, _ := filepath.Glob(dir)
		for _, match := range matches {
			for _, candidate := range names {
				path := filepath.Join(match, candidate)
				if _, err := exec.LookPath(path); err == nil {
					return path
				}
			}
		}
	}
	return name
}

// locateClientShell is LocateClient for a remote shell: it stores the found
// program in $variable, falling back to the bare name.
func locateClientShell(variable, name string) string {
	names := clientNames(name)
	var lookups []string
	for _, candidate := range names {
		lookups = append(lookups, "command -v "+candidate)
	}
	return variable + "=$( { " + strings.Join(lookups, " || ") + " || for d in " + strings.Join(clientSearchDirs, " ") +
		"; do for n in " + strings.Join(names, " ") + "; do [ -x \"$d/$n\" ] && echo \"$d/$n\" && exit 0; done; done; } 2>/dev/null | head -n 1); " +
		variable + "=${" + variable + ":-" + names[0] + "}"
}
