// panelctl provides local-only V4 administration without weakening HTTP authentication.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
)

const recoveryPasswordTTL = 15 * time.Minute

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		var notDone errRunNotDone
		if errors.As(err, &notDone) && notDone.status == "over_budget" {
			os.Exit(3)
		}
		os.Exit(1)
	}
}

type dbTarget struct {
	sqlitePath     string
	databaseURL    string
	postgresSchema string
	allowRemoteDB  bool
}

type adminStores struct {
	auth   *auth.Service
	audit  *audit.Service
	agents *agent.Repository
	close  func() error
}

func run(args []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("panelctl", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dbPath := flags.String("db", os.Getenv("PANEL_V4_DB_PATH"), "isolated V4 SQLite database path")
	databaseURL := flags.String("database-url", os.Getenv("PANEL_DATABASE_URL"), "PostgreSQL runtime database URL (PANEL_DATABASE_URL)")
	postgresSchema := flags.String("postgres-schema", os.Getenv("PANEL_POSTGRES_SCHEMA_PATH"), "PostgreSQL schema path (PANEL_POSTGRES_SCHEMA_PATH)")
	allowRemoteDB := flags.Bool("allow-remote-db", strings.EqualFold(os.Getenv("PANEL_DATABASE_ALLOW_REMOTE"), "true"), "allow non-loopback PostgreSQL host")
	if err := flags.Parse(args); err != nil {
		return err
	}
	explicitSQLite := false
	explicitPostgres := false
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "db":
			explicitSQLite = true
		case "database-url":
			explicitPostgres = true
		}
	})
	args = flags.Args()
	if len(args) > 0 && args[0] == "release-verify" {
		return releaseVerify(args[1:], output)
	}
	if len(args) > 0 && args[0] == "ai" {
		return aiCommand(args[1:], input, output)
	}
	if len(args) > 0 && args[0] == "backup" {
		return backupCommand(args[1:], input, output)
	}
	target := dbTarget{
		sqlitePath:     strings.TrimSpace(*dbPath),
		databaseURL:    strings.TrimSpace(*databaseURL),
		postgresSchema: strings.TrimSpace(*postgresSchema),
		allowRemoteDB:  *allowRemoteDB,
	}
	if explicitSQLite && !explicitPostgres {
		target.databaseURL = ""
	}
	if target.databaseURL == "" && target.sqlitePath == "" {
		return errors.New("--database-url / PANEL_DATABASE_URL or --db / PANEL_V4_DB_PATH is required for local administrative commands")
	}
	if len(args) < 2 {
		return errors.New("usage: panelctl [--database-url url | --db path] admin create --username name | admin reset-password --username name | agent enrollment create")
	}
	switch args[0] + " " + args[1] {
	case "admin create":
		return adminCreate(args[2:], target, input, output)
	case "admin reset-password":
		return adminResetPassword(args[2:], target, output)
	case "agent enrollment":
		if len(args) < 3 || args[2] != "create" {
			return errors.New("usage: panelctl [--database-url url | --db path] agent enrollment create")
		}
		return enrollmentCreate(args[3:], target, output)
	default:
		return errors.New("unsupported command")
	}
}

func openStores(target dbTarget, requireLocal bool) (*adminStores, error) {
	if target.databaseURL != "" {
		allowRemote := target.allowRemoteDB
		if requireLocal && allowRemote {
			// Local emergency recovery stays loopback-bound unless the operator
			// explicitly passed PANEL_DATABASE_ALLOW_REMOTE=true / --allow-remote-db.
			allowRemote = target.allowRemoteDB
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		runtimeDB, err := postgres.OpenRuntime(ctx, target.databaseURL, postgres.NormalizeSchemaPath(target.postgresSchema), allowRemote)
		if err != nil {
			return nil, err
		}
		auditSvc := audit.NewService(audit.NewPostgresStore(runtimeDB.DB))
		if key := strings.TrimSpace(os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY")); key != "" {
			auditSvc.SetChainKey(audit.ChainKey(key))
		}
		return &adminStores{
			auth:   auth.NewService(auth.NewPostgresStore(runtimeDB.DB), 0),
			audit:  auditSvc,
			agents: agent.NewPostgresRepository(runtimeDB.DB),
			close:  func() error { runtimeDB.Close(); return nil },
		}, nil
	}
	if requireLocal {
		if err := validateLocalDatabase(target.sqlitePath); err != nil {
			return nil, err
		}
	}
	m, err := open(target.sqlitePath)
	if err != nil {
		return nil, err
	}
	return &adminStores{
		auth:   auth.NewService(auth.NewSQLiteStore(m.Database()), 0),
		audit:  audit.NewService(audit.NewSQLiteStore(m.Database())),
		agents: agent.NewRepository(m.Database()),
		close:  m.Close,
	}, nil
}

func open(path string) (*migration.Service, error) {
	if path == "" {
		path = "data/v4-panel.db"
	}
	return migration.Open(path)
}
func adminCreate(args []string, target dbTarget, input io.Reader, output io.Writer) error {
	f := flag.NewFlagSet("admin create", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	username := f.String("username", "", "username")
	if err := f.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*username) == "" {
		return errors.New("username is required")
	}
	stores, err := openStores(target, false)
	if err != nil {
		return err
	}
	defer stores.close()
	exists, err := stores.auth.AdminExists(context.Background(), *username)
	if err != nil {
		return err
	}
	if exists {
		_, err = fmt.Fprintln(output, "admin already exists")
		return err
	}
	password, err := readSecret(input)
	if err != nil {
		return err
	}
	created, err := stores.auth.BootstrapAdmin(context.Background(), *username, password)
	if err != nil {
		return err
	}
	if created {
		_, err = fmt.Fprintln(output, "admin created")
	}
	return err
}
func enrollmentCreate(args []string, target dbTarget, output io.Writer) error {
	f := flag.NewFlagSet("agent enrollment create", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	if err := f.Parse(args); err != nil {
		return err
	}
	stores, err := openStores(target, false)
	if err != nil {
		return err
	}
	defer stores.close()
	token, _, err := stores.agents.IssueEnrollment(context.Background(), "panelctl", 0)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, token)
	return err
}

func adminResetPassword(args []string, target dbTarget, output io.Writer) error {
	f := flag.NewFlagSet("admin reset-password", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	username := f.String("username", "", "administrator username")
	if err := f.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*username) == "" {
		return errors.New("username is required")
	}
	stores, err := openStores(target, true)
	if err != nil {
		return err
	}
	defer stores.close()

	temporaryPassword, err := randomRecoveryPassword()
	if err != nil {
		return err
	}
	expiresAt := time.Now().UTC().Add(recoveryPasswordTTL)
	if _, err = stores.auth.ResetAdminPassword(context.Background(), *username, temporaryPassword, expiresAt); err != nil {
		writeRecoveryAudit(stores.audit, "failed", *username)
		return err
	}
	if err = stores.audit.Record(context.Background(), audit.Event{
		UserID:    "local-admin-recovery",
		Username:  localOperatorName(),
		Role:      "local-operator",
		Action:    "admin.password_reset",
		Target:    *username,
		Outcome:   "success",
		Message:   "administrative recovery completed",
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "temporary password: %s\nexpires at: %s\n", temporaryPassword, expiresAt.Format(time.RFC3339Nano))
	return err
}

func validateLocalDatabase(path string) error {
	if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
		return errors.New("admin recovery requires an absolute local database path")
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("local database is not available: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("admin recovery database must be a local regular file")
	}
	handle, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("admin recovery requires local database write access: %w", err)
	}
	return handle.Close()
}

func randomRecoveryPassword() (string, error) {
	value := make([]byte, 24)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func localOperatorName() string {
	for _, key := range []string{"USER", "USERNAME"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	return "local-operator"
}

func writeRecoveryAudit(auditService *audit.Service, outcome, target string) {
	if auditService == nil {
		return
	}
	_ = auditService.Record(context.Background(), audit.Event{
		UserID:    "local-admin-recovery",
		Username:  localOperatorName(),
		Role:      "local-operator",
		Action:    "admin.password_reset",
		Target:    target,
		Outcome:   outcome,
		Message:   "administrative recovery failed",
		CreatedAt: time.Now().UTC(),
	})
}
func readSecret(input io.Reader) (string, error) {
	value, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && value != "") {
		return "", err
	}
	value = strings.TrimSuffix(value, "\n")
	value = strings.TrimSuffix(value, "\r")
	if value == "" {
		return "", fmt.Errorf("secret is required")
	}
	return value, nil
}
