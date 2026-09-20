// panel-migrate applies the V1.1 PostgreSQL schema and, when requested,
// performs a read-only SQLite to PostgreSQL migration with verification.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/postgres"
)

func main() {
	dsn := strings.TrimSpace(os.Getenv("PANEL_DATABASE_URL"))
	schema := flag.String("schema", filepath.FromSlash("internal/migration/postgres_schema.sql"), "PostgreSQL schema file")
	source := flag.String("source-sqlite", "", "optional historical SQLite source; opened read-only")
	reportPath := flag.String("report", "", "optional JSON migration report path")
	timeout := flag.Duration("timeout", 2*time.Minute, "migration timeout")
	bootstrapEnv := flag.String("bootstrap-env", "", "write a mode-0600 PANEL_DATABASE_URL environment file")
	bootstrapDatabase := flag.String("bootstrap-database", "server_panel", "bootstrap database name")
	bootstrapUser := flag.String("bootstrap-user", "panel_user", "bootstrap least-privilege role")
	bootstrapHost := flag.String("bootstrap-host", "127.0.0.1", "bootstrap database host")
	bootstrapPort := flag.Int("bootstrap-port", 5432, "bootstrap database port")
	bootstrapSSLMode := flag.String("bootstrap-sslmode", "disable", "bootstrap sslmode")
	bootstrapAllowRemote := flag.Bool("bootstrap-allow-remote", false, "allow a non-loopback bootstrap host")
	bootstrapOnly := flag.Bool("bootstrap-only", false, "generate/bootstrap and exit without applying schema")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	if strings.TrimSpace(*bootstrapEnv) != "" {
		plan, err := postgres.NewBootstrapPlan(postgres.BootstrapOptions{Database: *bootstrapDatabase, User: *bootstrapUser, Host: *bootstrapHost, Port: *bootstrapPort, SSLMode: *bootstrapSSLMode, AllowRemote: *bootstrapAllowRemote})
		if err != nil {
			fatal(err)
		}
		if adminDSN := strings.TrimSpace(os.Getenv("PANEL_BOOTSTRAP_ADMIN_URL")); adminDSN != "" {
			if err := postgres.BootstrapDatabase(ctx, adminDSN, plan); err != nil {
				fatal(err)
			}
		}
		if err := postgres.WriteEnvironmentFile(*bootstrapEnv, plan); err != nil {
			fatal(err)
		}
		if *bootstrapOnly {
			body, _ := json.Marshal(map[string]any{"bootstrap": plan.RedactedSummary(), "environmentFile": *bootstrapEnv, "administratorConfigured": strings.TrimSpace(os.Getenv("PANEL_BOOTSTRAP_ADMIN_URL")) != ""})
			fmt.Println(string(body))
			return
		}
		if dsn == "" {
			dsn = plan.DSN
		}
	}
	if dsn == "" {
		fatal(errors.New("PANEL_DATABASE_URL is required"))
	}
	if err := postgres.ValidateDSN(dsn, postgres.PoolOptions{AllowSuperuser: true, AllowRemote: true}); err != nil {
		fatal(err)
	}
	*schema = postgres.NormalizeSchemaPath(*schema)
	if _, err := os.Stat(*schema); err != nil {
		fatal(fmt.Errorf("schema file: %w", err))
	}
	pool, err := postgres.NewPool(ctx, dsn, postgres.PoolOptions{AllowSuperuser: true, AllowRemote: true, MaxConns: 4, MinConns: 1})
	if err != nil {
		fatal(err)
	}
	defer pool.Close()
	if err := postgres.ApplySchema(ctx, pool, *schema); err != nil {
		fatal(err)
	}
	version, err := postgres.VerifySchema(ctx, pool)
	if err != nil {
		fatal(err)
	}
	result := map[string]any{"schemaVersion": version, "schemaDigest": mustDigest(*schema), "connection": postgres.ConnectionSummary(dsn)}
	if strings.TrimSpace(*source) != "" {
		sourceDB, sourceErr := postgres.OpenSQLiteSource(*source)
		if sourceErr != nil {
			fatal(sourceErr)
		}
		defer sourceDB.Close()
		report, migrateErr := postgres.MigrateSQLite(ctx, sourceDB, pool, *source)
		result["migration"] = report
		if migrateErr != nil {
			writeReport(*reportPath, result)
			fatal(migrateErr)
		}
	}
	writeReport(*reportPath, result)
	body, _ := json.Marshal(result)
	fmt.Println(string(body))
}

func mustDigest(path string) string {
	digest, err := postgres.SchemaDigest(path)
	if err != nil {
		return ""
	}
	return digest
}

func writeReport(path string, value map[string]any) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		fatal(err)
	}
	if err := os.WriteFile(path, append(body, '\n'), 0600); err != nil {
		fatal(fmt.Errorf("write migration report: %w", err))
	}
}

func fatal(err error) {
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(1)
}

// postgresConnection is retained as a small compatibility seam for tooling
// tests. Runtime migration uses internal/postgres and never passes a DSN in
// child-process arguments.
type postgresConnection struct {
	Database string
	Host     string
	Port     string
	User     string
	Password string
	SSLMode  string
}

func parseConnection(raw string) (postgresConnection, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return postgresConnection{}, errors.New("invalid PostgreSQL DSN")
	}
	database := strings.TrimPrefix(parsed.Path, "/")
	if database == "" {
		database = parsed.Query().Get("dbname")
	}
	if database == "" {
		return postgresConnection{}, errors.New("PostgreSQL DSN database is required")
	}
	connection := postgresConnection{Database: database, Host: parsed.Hostname(), Port: parsed.Port(), SSLMode: parsed.Query().Get("sslmode")}
	if parsed.User != nil {
		connection.User = parsed.User.Username()
		connection.Password, _ = parsed.User.Password()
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
		environment = append(environment, "PGPASSWORD="+c.Password)
	}
	if c.SSLMode != "" {
		environment = append(environment, "PGSSLMODE="+c.SSLMode)
	}
	return environment
}
