// panelctl provides local-only V4 administration without weakening HTTP authentication.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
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
)

const recoveryPasswordTTL = 15 * time.Minute

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(args []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("panelctl", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dbPath := flags.String("db", os.Getenv("PANEL_V4_DB_PATH"), "isolated V4 SQLite database path")
	if err := flags.Parse(args); err != nil {
		return err
	}
	args = flags.Args()
	if len(args) > 0 && args[0] == "release-verify" {
		return releaseVerify(args[1:], output)
	}
	if len(args) > 0 && args[0] == "backup" {
		return backupCommand(args[1:], input, output)
	}
	if strings.TrimSpace(*dbPath) == "" {
		return errors.New("--db or PANEL_V4_DB_PATH is required for local administrative commands")
	}
	if len(args) < 2 {
		return errors.New("usage: panelctl [--db path] admin create --username name | admin reset-password --username name | agent enrollment create")
	}
	switch args[0] + " " + args[1] {
	case "admin create":
		return adminCreate(args[2:], *dbPath, input, output)
	case "admin reset-password":
		return adminResetPassword(args[2:], *dbPath, output)
	case "agent enrollment":
		if len(args) < 3 || args[2] != "create" {
			return errors.New("usage: panelctl [--db path] agent enrollment create")
		}
		return enrollmentCreate(args[3:], *dbPath, output)
	default:
		return errors.New("unsupported command")
	}
}
func open(path string) (*migration.Service, error) {
	if path == "" {
		path = "data/v4-panel.db"
	}
	return migration.Open(path)
}
func adminCreate(args []string, path string, input io.Reader, output io.Writer) error {
	f := flag.NewFlagSet("admin create", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	username := f.String("username", "", "username")
	if err := f.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*username) == "" {
		return errors.New("username is required")
	}
	m, err := open(path)
	if err != nil {
		return err
	}
	defer m.Close()
	service := auth.NewService(auth.NewSQLiteStore(m.Database()), 0)
	exists, err := service.AdminExists(context.Background(), *username)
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
	created, err := service.BootstrapAdmin(context.Background(), *username, password)
	if err != nil {
		return err
	}
	if created {
		_, err = fmt.Fprintln(output, "admin created")
	}
	return err
}
func enrollmentCreate(args []string, path string, output io.Writer) error {
	f := flag.NewFlagSet("agent enrollment create", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	if err := f.Parse(args); err != nil {
		return err
	}
	m, err := open(path)
	if err != nil {
		return err
	}
	defer m.Close()
	token, _, err := agent.NewRepository(m.Database()).IssueEnrollment(context.Background(), "panelctl", 0)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, token)
	return err
}

func adminResetPassword(args []string, path string, output io.Writer) error {
	f := flag.NewFlagSet("admin reset-password", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	username := f.String("username", "", "administrator username")
	if err := f.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*username) == "" {
		return errors.New("username is required")
	}
	if err := validateLocalDatabase(path); err != nil {
		return err
	}
	m, err := open(path)
	if err != nil {
		return err
	}
	defer m.Close()

	temporaryPassword, err := randomRecoveryPassword()
	if err != nil {
		return err
	}
	expiresAt := time.Now().UTC().Add(recoveryPasswordTTL)
	service := auth.NewService(auth.NewSQLiteStore(m.Database()), 0)
	if _, err = service.ResetAdminPassword(context.Background(), *username, temporaryPassword, expiresAt); err != nil {
		writeRecoveryAudit(m.Database(), "failed", *username)
		return err
	}
	auditService := audit.NewService(audit.NewSQLiteStore(m.Database()))
	if err = auditService.Record(context.Background(), audit.Event{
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

func writeRecoveryAudit(database *sql.DB, outcome, target string) {
	_ = audit.NewService(audit.NewSQLiteStore(database)).Record(context.Background(), audit.Event{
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
