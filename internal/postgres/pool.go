// Package postgres owns the V1.1 business-database runtime boundary.
// SQLite remains a migration/fixture source; production callers must use the
// bounded pgxpool returned here.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidDSN       = errors.New("invalid PostgreSQL connection string")
	ErrSuperuserDenied  = errors.New("PostgreSQL superuser is not allowed for panel runtime")
	ErrRemoteHostDenied = errors.New("PostgreSQL remote host is disabled by default")
)

// PoolOptions bounds database resources and makes the security posture
// explicit. AllowRemote and AllowSuperuser are intentionally opt-in and are
// suitable for migration/bootstrap tooling only, never the panel runtime.
type PoolOptions struct {
	MaxConns        int32
	MinConns        int32
	MaxConnLifetime time.Duration
	MaxConnIdleTime time.Duration
	HealthCheck     time.Duration
	AllowRemote     bool
	AllowSuperuser  bool
}

func (o PoolOptions) withDefaults() PoolOptions {
	if o.MaxConns <= 0 {
		o.MaxConns = 8
	}
	if o.MinConns < 0 {
		o.MinConns = 0
	}
	if o.MinConns > o.MaxConns {
		o.MinConns = o.MaxConns
	}
	if o.MaxConnLifetime <= 0 {
		o.MaxConnLifetime = 30 * time.Minute
	}
	if o.MaxConnIdleTime <= 0 {
		o.MaxConnIdleTime = 5 * time.Minute
	}
	if o.HealthCheck <= 0 {
		o.HealthCheck = 30 * time.Second
	}
	return o
}

// ValidateDSN applies the runtime safety policy without opening a network
// connection. It accepts postgres:// and postgresql:// URLs plus Unix socket
// DSNs expressed as postgresql:///db?host=/var/run/postgresql.
func ValidateDSN(raw string, options PoolOptions) error {
	options = options.withDefaults()
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return ErrInvalidDSN
	}
	if strings.TrimSpace(strings.TrimPrefix(parsed.Path, "/")) == "" && strings.TrimSpace(parsed.Query().Get("dbname")) == "" {
		return fmt.Errorf("%w: database name is required", ErrInvalidDSN)
	}
	username := ""
	if parsed.User != nil {
		username = parsed.User.Username()
	}
	if username == "" {
		username = parsed.Query().Get("user")
	}
	if (strings.EqualFold(username, "postgres") || strings.EqualFold(parsed.Query().Get("user"), "postgres")) && !options.AllowSuperuser {
		return ErrSuperuserDenied
	}
	host := parsed.Hostname()
	if host == "" {
		host = parsed.Query().Get("host")
	}
	if host == "" || strings.HasPrefix(host, "/") || options.AllowRemote {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() {
			return nil
		}
		return ErrRemoteHostDenied
	}
	// Localhost and a local Unix socket are safe defaults. Hostnames are
	// resolved by libpq, so reject non-local names unless explicitly enabled.
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	return ErrRemoteHostDenied
}

// NewPool creates a bounded pgxpool. Passwords remain in the connection URL
// consumed by pgx and are never logged or placed in process arguments by the
// panel; callers should source the URL from a protected environment/file.
func NewPool(ctx context.Context, dsn string, options PoolOptions) (*pgxpool.Pool, error) {
	options = options.withDefaults()
	if err := ValidateDSN(dsn, options); err != nil {
		return nil, err
	}
	config, err := pgxpool.ParseConfig(strings.TrimSpace(dsn))
	if err != nil {
		return nil, fmt.Errorf("parse PostgreSQL DSN: %w", err)
	}
	config.MaxConns = options.MaxConns
	config.MinConns = options.MinConns
	config.MaxConnLifetime = options.MaxConnLifetime
	config.MaxConnIdleTime = options.MaxConnIdleTime
	config.HealthCheckPeriod = options.HealthCheck
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("open PostgreSQL pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("PostgreSQL health check: %w", err)
	}
	return pool, nil
}

// ConnectionSummary is safe to include in an acceptance report. It excludes
// passwords and full connection strings.
func ConnectionSummary(dsn string) map[string]any {
	parsed, err := url.Parse(strings.TrimSpace(dsn))
	if err != nil {
		return map[string]any{"valid": false}
	}
	host := parsed.Hostname()
	if host == "" {
		host = parsed.Query().Get("host")
	}
	port := parsed.Port()
	if port == "" {
		port = "5432"
	}
	if _, err := strconv.Atoi(port); err != nil {
		port = "invalid"
	}
	return map[string]any{
		"valid":    parsed.Scheme == "postgres" || parsed.Scheme == "postgresql",
		"host":     host,
		"port":     port,
		"database": strings.TrimPrefix(parsed.Path, "/"),
		"user": func() string {
			if parsed.User == nil {
				return ""
			}
			return parsed.User.Username()
		}(),
	}
}
