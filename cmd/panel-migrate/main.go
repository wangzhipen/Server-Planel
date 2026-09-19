// panel-migrate bootstraps the V1.1 PostgreSQL business schema. It is
// intentionally separate from the panel process so a failed migration cannot
// start a partially initialized runtime.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	dsn := strings.TrimSpace(os.Getenv("PANEL_DATABASE_URL"))
	schema := flag.String("schema", filepath.FromSlash("internal/migration/postgres_schema.sql"), "PostgreSQL schema file")
	timeout := flag.Duration("timeout", 2*time.Minute, "migration timeout")
	flag.Parse()
	if !strings.HasPrefix(strings.ToLower(dsn), "postgres://") && !strings.HasPrefix(strings.ToLower(dsn), "postgresql://") {
		fatal(errors.New("PANEL_DATABASE_URL must be a PostgreSQL DSN"))
	}
	if strings.TrimSpace(*schema) == "" {
		fatal(errors.New("schema file is required"))
	}
	if _, err := os.Stat(*schema); err != nil {
		fatal(fmt.Errorf("schema file: %w", err))
	}
	connection, err := parseConnection(dsn)
	if err != nil {
		fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	command := exec.CommandContext(ctx, "psql", "--no-psqlrc", "--set=ON_ERROR_STOP=1", "--dbname", connection.Database, "--file", *schema)
	command.Env = connection.Environment()
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		fatal(fmt.Errorf("postgres migration failed: %w", err))
	}
	fmt.Println("POSTGRES_SCHEMA_VERSION=16")
}

type postgresConnection struct {
	Database string
	Host     string
	Port     string
	User     string
	Password string
	SSLMode  string
}

func parseConnection(raw string) (postgresConnection, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return postgresConnection{}, fmt.Errorf("invalid PostgreSQL DSN: %w", err)
	}
	if parsed.Hostname() == "" && parsed.Path == "" {
		return postgresConnection{}, errors.New("PostgreSQL DSN must include a database")
	}
	database := strings.TrimPrefix(parsed.Path, "/")
	if database == "" {
		if value := parsed.Query().Get("dbname"); value != "" {
			database = value
		}
	}
	if database == "" {
		return postgresConnection{}, errors.New("PostgreSQL DSN database is required")
	}
	connection := postgresConnection{Database: database, Host: parsed.Hostname(), Port: parsed.Port(), SSLMode: parsed.Query().Get("sslmode")}
	if parsed.User != nil {
		connection.User = parsed.User.Username()
		if password, ok := parsed.User.Password(); ok {
			connection.Password = password
		}
	}
	return connection, nil
}

func (c postgresConnection) Environment() []string {
	environment := make([]string, 0, len(os.Environ())+6)
	for _, item := range os.Environ() {
		if strings.HasPrefix(item, "PANEL_DATABASE_URL=") || strings.HasPrefix(item, "PGPASSWORD=") || strings.HasPrefix(item, "PGHOST=") || strings.HasPrefix(item, "PGPORT=") || strings.HasPrefix(item, "PGUSER=") || strings.HasPrefix(item, "PGDATABASE=") || strings.HasPrefix(item, "PGSSLMODE=") {
			continue
		}
		environment = append(environment, item)
	}
	if c.Host != "" {
		environment = append(environment, "PGHOST="+c.Host)
	}
	if c.Port != "" {
		environment = append(environment, "PGPORT="+c.Port)
	}
	if c.User != "" {
		environment = append(environment, "PGUSER="+c.User)
	}
	if c.Password != "" {
		// psql reads the password from its environment without exposing it in
		// argv; it is never printed or persisted by this command.
		environment = append(environment, "PGPASSWORD="+c.Password)
	}
	if c.SSLMode != "" {
		environment = append(environment, "PGSSLMODE="+c.SSLMode)
	}
	return environment
}

func fatal(err error) {
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(1)
}
