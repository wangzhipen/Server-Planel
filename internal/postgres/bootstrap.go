package postgres

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var bootstrapIdentifier = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// BootstrapOptions describes a local, least-privilege PostgreSQL bootstrap.
// The generated secret is deliberately kept out of summaries and command-line
// arguments; callers should write it to a mode-0600 environment file.
type BootstrapOptions struct {
	Host        string
	Port        int
	Database    string
	User        string
	AllowRemote bool
	SSLMode     string
}

type BootstrapPlan struct {
	Options BootstrapOptions
	Secret  string
	DSN     string
}

func NewBootstrapPlan(options BootstrapOptions) (BootstrapPlan, error) {
	options.Host = strings.TrimSpace(options.Host)
	options.Database = strings.TrimSpace(options.Database)
	options.User = strings.TrimSpace(options.User)
	if options.Host == "" {
		options.Host = "127.0.0.1"
	}
	if options.Port == 0 {
		options.Port = 5432
	}
	if options.SSLMode == "" {
		options.SSLMode = "disable"
	}
	if !bootstrapIdentifier.MatchString(options.Database) || !bootstrapIdentifier.MatchString(options.User) {
		return BootstrapPlan{}, errors.New("database and user must be safe lowercase identifiers")
	}
	if strings.EqualFold(options.User, "postgres") {
		return BootstrapPlan{}, ErrSuperuserDenied
	}
	if !options.AllowRemote && options.Host != "127.0.0.1" && options.Host != "localhost" && options.Host != "::1" {
		return BootstrapPlan{}, ErrRemoteHostDenied
	}
	secretBytes := make([]byte, 32)
	if _, err := rand.Read(secretBytes); err != nil {
		return BootstrapPlan{}, fmt.Errorf("generate PostgreSQL secret: %w", err)
	}
	secret := base64.RawURLEncoding.EncodeToString(secretBytes)
	dsn := fmt.Sprintf("postgresql://%s:%s@%s:%d/%s?sslmode=%s", options.User, secret, options.Host, options.Port, options.Database, options.SSLMode)
	return BootstrapPlan{Options: options, Secret: secret, DSN: dsn}, nil
}

// WriteEnvironmentFile writes only the runtime URL with restrictive mode.
// Existing files are replaced only at the explicitly supplied path.
func WriteEnvironmentFile(path string, plan BootstrapPlan) error {
	path = strings.TrimSpace(path)
	if path == "" || plan.DSN == "" {
		return errors.New("environment path and bootstrap plan are required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	body := []byte("PANEL_DATABASE_URL=" + plan.DSN + "\n")
	if err := os.WriteFile(path, body, 0600); err != nil {
		return err
	}
	return os.Chmod(path, 0600)
}

func (p BootstrapPlan) RedactedSummary() map[string]any {
	return map[string]any{"host": p.Options.Host, "port": p.Options.Port, "database": p.Options.Database, "user": p.Options.User, "sslmode": p.Options.SSLMode, "secretGenerated": p.Secret != ""}
}

// BootstrapDatabase creates the least-privilege role and database using an
// administrator connection supplied through the environment. Identifiers and
// password literals are quoted by PostgreSQL's format() function; secrets are
// never interpolated by the caller or exposed in process arguments.
func BootstrapDatabase(ctx context.Context, adminDSN string, plan BootstrapPlan) error {
	if plan.Secret == "" || plan.Options.Database == "" || plan.Options.User == "" {
		return errors.New("complete bootstrap plan is required")
	}
	if err := ValidateDSN(adminDSN, PoolOptions{AllowRemote: true, AllowSuperuser: true}); err != nil {
		return fmt.Errorf("validate bootstrap administrator DSN: %w", err)
	}
	pool, err := NewPool(ctx, adminDSN, PoolOptions{AllowRemote: true, AllowSuperuser: true, MaxConns: 2, MinConns: 1})
	if err != nil {
		return err
	}
	defer pool.Close()
	var roleExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname=$1)`, plan.Options.User).Scan(&roleExists); err != nil {
		return err
	}
	var roleStatement string
	if roleExists {
		if err := pool.QueryRow(ctx, `SELECT format('ALTER ROLE %I LOGIN PASSWORD %L', $1::text, $2::text)`, plan.Options.User, plan.Secret).Scan(&roleStatement); err != nil {
			return err
		}
	} else {
		if err := pool.QueryRow(ctx, `SELECT format('CREATE ROLE %I LOGIN PASSWORD %L', $1::text, $2::text)`, plan.Options.User, plan.Secret).Scan(&roleStatement); err != nil {
			return err
		}
	}
	if _, err := pool.Exec(ctx, roleStatement); err != nil {
		return fmt.Errorf("provision panel role: %w", err)
	}
	var databaseExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname=$1)`, plan.Options.Database).Scan(&databaseExists); err != nil {
		return err
	}
	if !databaseExists {
		var statement string
		if err := pool.QueryRow(ctx, `SELECT format('CREATE DATABASE %I OWNER %I', $1::text, $2::text)`, plan.Options.Database, plan.Options.User).Scan(&statement); err != nil {
			return err
		}
		if _, err := pool.Exec(ctx, statement); err != nil {
			return fmt.Errorf("create panel database: %w", err)
		}
	}
	return nil
}
