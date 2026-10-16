//go:build windows

package agentclient

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	"golang.org/x/sys/windows/registry"
)

// Windows database servers are found the way an administrator would: from
// the services they run as (MySQL80, MariaDB, postgresql-x64-16, Redis,
// MSSQL$SQLEXPRESS ...) and the usual install directories.

// windowsClientDirs are the usual install directories (globs allowed).
var windowsClientDirs = []string{
	`C:\Program Files\MySQL\MySQL Server *\bin`, `C:\Program Files\MariaDB *\bin`, `C:\Program Files\PostgreSQL\*\bin`,
	`C:\xampp\mysql\bin`, `C:\phpstudy_pro\Extensions\MySQL*\bin`, `C:\tools\mysql\current\bin`, `C:\Program Files\Redis`,
}

// windowsDatabaseEngines maps service-name patterns to the unit names the
// database page reads ("service <unit> <state>").
var windowsDatabaseEngines = []struct {
	unit     string
	patterns []string
}{
	{"mysql", []string{"MySQL*"}},
	{"mariadb", []string{"MariaDB*"}},
	{"postgresql", []string{"postgresql*"}},
	{"redis", []string{"Redis*", "Memurai*"}},
	{"mssql", []string{"MSSQLSERVER", "MSSQL$*"}},
}

// serviceBinaryDirs returns the directories of the programs that services
// matching the patterns run (from their registry ImagePath).
func serviceBinaryDirs(patterns ...string) []string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services`, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer key.Close()
	names, _ := key.ReadSubKeyNames(-1)
	var dirs []string
	for _, name := range names {
		matched := false
		for _, pattern := range patterns {
			matched = matched || matchesPattern(name, pattern)
		}
		if !matched {
			continue
		}
		service, err := registry.OpenKey(key, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		image, _, _ := service.GetStringValue("ImagePath")
		service.Close()
		if program := imageProgram(image); program != "" {
			dirs = append(dirs, filepath.Dir(program))
		}
	}
	return dirs
}

// imageProgram extracts the executable from a service command line
// ("C:\Program Files\MySQL\...\mysqld.exe" --defaults-file=... MySQL80).
func imageProgram(image string) string {
	image = strings.TrimSpace(image)
	if strings.HasPrefix(image, `"`) {
		if end := strings.Index(image[1:], `"`); end >= 0 {
			return image[1 : end+1]
		}
		return ""
	}
	if index := strings.Index(strings.ToLower(image), ".exe"); index >= 0 {
		return image[:index+4]
	}
	return ""
}

func locateDatabaseClient(name string) string {
	if found := databaseservice.LocateClient(name); found != name {
		return found
	}
	candidates := []string{name}
	switch name {
	case "mariadb":
		candidates = []string{"mariadb", "mysql"}
	case "mysql":
		candidates = []string{"mysql", "mariadb"}
	case "mariadb-dump":
		candidates = []string{"mariadb-dump", "mysqldump"}
	case "mysqldump":
		candidates = []string{"mysqldump", "mariadb-dump"}
	}
	dirs := serviceBinaryDirs("MySQL*", "MariaDB*", "postgresql*", "Redis*")
	for _, pattern := range windowsClientDirs {
		matches, _ := filepath.Glob(pattern)
		dirs = append(dirs, matches...)
	}
	for _, dir := range dirs {
		for _, candidate := range candidates {
			if path, err := exec.LookPath(filepath.Join(dir, candidate)); err == nil {
				return path
			}
		}
	}
	return name
}

// windowsDatabaseStatus prints the database status rows for this host.
func windowsDatabaseStatus() string {
	states := windowsServiceStates()
	var rows []string
	for _, engine := range windowsDatabaseEngines {
		state := ""
		for name, running := range states {
			for _, pattern := range engine.patterns {
				if matchesPattern(name, pattern) {
					if running {
						state = "active"
					} else if state == "" {
						state = "inactive"
					}
				}
			}
		}
		if state != "" {
			rows = append(rows, "service "+engine.unit+" "+state)
		}
	}
	version := func(program string, args ...string) string {
		path := locateDatabaseClient(program)
		if path == program {
			return ""
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		output, err := exec.CommandContext(ctx, path, args...).Output()
		if err != nil {
			return ""
		}
		line := strings.TrimSpace(strings.SplitN(string(output), "\n", 2)[0])
		// mysqld prints its full path first ("C:\...\MySQL Server 8.0\bin\mysqld.exe  Ver 8.0.29"),
		// whose directory name would read as the version.
		if rest, ok := strings.CutPrefix(line, path); ok {
			line = program + " " + strings.TrimSpace(rest)
		}
		return line
	}
	// The server binary reports the server version; the client only its own.
	if text := version("mysqld", "--version"); text != "" {
		rows = append(rows, "version mysql "+text)
	} else if text := version("mysql", "--version"); text != "" {
		rows = append(rows, "version mysql "+text)
	}
	if text := version("psql", "--version"); text != "" {
		rows = append(rows, "version postgresql "+text)
	}
	if text := version("redis-server", "--version"); text != "" {
		rows = append(rows, "version redis "+text)
	}
	return strings.Join(rows, "\n") + "\n"
}

// windowsDatabaseManageable reports whether a MySQL/MariaDB or PostgreSQL
// client and its dump tool are available (the database page needs both).
func windowsDatabaseManageable() bool {
	for _, pair := range [][2]string{{"mysql", "mysqldump"}, {"psql", "pg_dump"}} {
		if locateDatabaseClient(pair[0]) != pair[0] && locateDatabaseClient(pair[1]) != pair[1] {
			return true
		}
	}
	return false
}

// windowsDatabaseOperation serves the "database" operation area (service
// and version rows; the Redis and PostgreSQL readiness views).
func windowsDatabaseOperation(request protocol.OperationRequest) (string, error) {
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
	case "status":
		return windowsDatabaseStatus(), nil
	case "redis_status", "postgres_status":
		status := windowsDatabaseStatus()
		return status, nil
	}
	return "", errOperationInvalid
}
