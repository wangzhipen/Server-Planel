// Command panel-admin bootstraps an administrator in the PostgreSQL runtime.
// Credentials are read from the environment so they never appear in argv or
// command output. It is intended for isolated acceptance/bootstrap hosts.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
)

func main() {
	// Subcommands for the server console:
	//   server-panel-admin reset-password <user>
	//   server-panel-admin reset-mfa <user>
	//   server-panel-admin allow-all-addresses
	// They read the database address from /etc/server-panel.env, so an
	// administrator locked out of the browser needs nothing else.
	if len(os.Args) > 1 && os.Args[1] == "rotate-key" {
		if err := rotateKey(os.Args[2:]); err != nil {
			fatal(err)
		}
		return
	}
	if action, user, ok := parseCommand(os.Args[1:]); ok {
		_ = os.Setenv("PANEL_ADMIN_ACTION", action)
		if user != "" {
			_ = os.Setenv("PANEL_ADMIN_USER", user)
		}
		if strings.TrimSpace(os.Getenv("PANEL_DATABASE_URL")) == "" {
			if dsn := envFileValue(panelEnvFile, "PANEL_DATABASE_URL"); dsn != "" {
				_ = os.Setenv("PANEL_DATABASE_URL", dsn)
			}
		}
	} else if len(os.Args) > 1 {
		fatal(errors.New(usage))
	}
	dsn := strings.TrimSpace(os.Getenv("PANEL_DATABASE_URL"))
	username := strings.TrimSpace(os.Getenv("PANEL_ADMIN_USER"))
	if os.Getenv("PANEL_ADMIN_ACTION") == "allow-all-addresses" {
		if dsn == "" {
			fatal(errors.New("PANEL_DATABASE_URL is not set and " + panelEnvFile + " has none"))
		}
		allowAllAddresses(dsn)
		return
	}
	if os.Getenv("PANEL_ADMIN_ACTION") == "issue-agent-token" {
		hostID := strings.TrimSpace(os.Getenv("PANEL_AGENT_HOST_ID"))
		if dsn == "" || hostID == "" {
			fatal(errors.New("PANEL_DATABASE_URL and PANEL_AGENT_HOST_ID are required to issue an Agent enrollment token"))
		}
		issueAgentToken(dsn, hostID)
		return
	}
	if os.Getenv("PANEL_ADMIN_ACTION") == "create-first-admin" {
		if dsn == "" || username == "" {
			fatal(errors.New("PANEL_DATABASE_URL is not set and " + panelEnvFile + " has none"))
		}
		createFirstAdmin(dsn, username)
		return
	}
	if os.Getenv("PANEL_ADMIN_ACTION") == "reset-password" {
		if dsn == "" || username == "" {
			fatal(errors.New("PANEL_DATABASE_URL and PANEL_ADMIN_USER are required for password recovery"))
		}
		resetAdminPassword(dsn, username)
		return
	}
	if os.Getenv("PANEL_ADMIN_ACTION") == "reset-mfa" {
		if dsn == "" || username == "" {
			fatal(errors.New("PANEL_DATABASE_URL and PANEL_ADMIN_USER are required to reset two-factor authentication"))
		}
		resetAdminMFA(dsn, username)
		return
	}
	password := os.Getenv("PANEL_ADMIN_PASSWORD")
	if dsn == "" || username == "" || password == "" {
		fatal(errors.New("PANEL_DATABASE_URL, PANEL_ADMIN_USER and PANEL_ADMIN_PASSWORD are required"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runtime, err := postgres.OpenRuntime(ctx, dsn, os.Getenv("PANEL_POSTGRES_SCHEMA_PATH"), false)
	if err != nil {
		fatal(err)
	}
	defer runtime.Close()
	service := auth.NewService(auth.NewPostgresStore(runtime.DB), 2*time.Hour)
	created, err := service.BootstrapAdmin(ctx, username, password)
	if err != nil {
		fatal(err)
	}
	if created {
		fmt.Println("admin bootstrapped")
	} else {
		fmt.Println("admin already exists")
	}
}

// resetAdminMFA turns off two-factor sign-in from the server console: the way
// back for the only administrator who lost the authenticator.
func resetAdminMFA(dsn, username string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runtime, err := postgres.OpenRuntime(ctx, dsn, os.Getenv("PANEL_POSTGRES_SCHEMA_PATH"), false)
	if err != nil {
		fatal(err)
	}
	defer runtime.Close()
	result, err := runtime.DB.ExecContext(ctx, `UPDATE users SET totp_enabled=false, totp_secret='', updated_at=CURRENT_TIMESTAMP WHERE username=$1 AND deleted_at IS NULL`, username)
	if err != nil {
		fatal(err)
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		fatal(errors.New("no such user"))
	}
	auditService := newAuditService(runtime.DB)
	if err = auditService.Record(ctx, audit.Event{
		UserID: "local-admin-recovery", Username: "local-operator", Role: "local-operator",
		Action: "admin.mfa_reset", Target: username, Outcome: "success",
		Message: "two-factor authentication turned off from the server console", CreatedAt: time.Now().UTC(),
	}); err != nil {
		fatal(errors.New("two-factor authentication was reset but the audit write failed"))
	}
	fmt.Println("two-factor authentication is off for " + username)
}

// createFirstAdmin is run by install.sh: when the panel has no administrator
// yet it creates one with a random one-time password, valid for a day and
// changed at the first sign-in, and prints only that password on stdout.
// With an administrator already present (a reused database) it changes
// nothing and prints nothing.
func createFirstAdmin(dsn, username string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runtime, err := postgres.OpenRuntime(ctx, dsn, os.Getenv("PANEL_POSTGRES_SCHEMA_PATH"), false)
	if err != nil {
		fatal(err)
	}
	defer runtime.Close()
	var exists bool
	if err := runtime.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND deleted_at IS NULL)`).Scan(&exists); err != nil {
		fatal(err)
	}
	if exists {
		fmt.Fprintln(os.Stderr, "an administrator already exists; nothing was created")
		return
	}
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		fatal(errors.New("could not generate the initial password"))
	}
	password := base64.RawURLEncoding.EncodeToString(raw)
	service := auth.NewService(auth.NewPostgresStore(runtime.DB), 2*time.Hour)
	if _, err := service.BootstrapAdmin(ctx, username, password); err != nil {
		fatal(err)
	}
	// One-time: the sign-in asks for a new password straight away.
	if _, err := service.ResetAdminPassword(ctx, username, password, time.Now().UTC().Add(24*time.Hour)); err != nil {
		fatal(errors.New("the administrator was created but the one-time password could not be set; run server-panel-admin reset-password " + username))
	}
	_ = newAuditService(runtime.DB).Record(ctx, audit.Event{
		UserID: "local-install", Username: "install", Role: "local-operator",
		Action: "admin.bootstrap", Target: username, Outcome: "success",
		Message: "first administrator created by the installer", CreatedAt: time.Now().UTC(),
	})
	fmt.Fprintln(os.Stdout, password)
}

func resetAdminPassword(dsn, username string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runtime, err := postgres.OpenRuntime(ctx, dsn, os.Getenv("PANEL_POSTGRES_SCHEMA_PATH"), false)
	if err != nil {
		fatal(err)
	}
	defer runtime.Close()
	passwordBytes := make([]byte, 32)
	if _, err = rand.Read(passwordBytes); err != nil {
		fatal(errors.New("could not generate recovery credential"))
	}
	password := base64.RawURLEncoding.EncodeToString(passwordBytes)
	store := auth.NewPostgresStore(runtime.DB)
	service := auth.NewService(store, 2*time.Hour)
	if _, err = service.ResetAdminPassword(ctx, username, password, time.Now().UTC().Add(15*time.Minute)); err != nil {
		fatal(err)
	}
	// Exercise the exact PostgreSQL authentication path before handing the
	// generated credential to the local operator. Authentication consumes the
	// one-time marker, so restore it with the same credential for browser login.
	if _, err = store.Authenticate(ctx, username, password); err != nil {
		fatal(fmt.Errorf("recovery credential verification failed: %w", err))
	}
	if _, err = service.ResetAdminPassword(ctx, username, password, time.Now().UTC().Add(15*time.Minute)); err != nil {
		fatal(errors.New("recovery credential verification passed but final reset failed"))
	}
	auditService := newAuditService(runtime.DB)
	if err = auditService.Record(ctx, audit.Event{
		UserID: "local-admin-recovery", Username: "isolated-acceptance-operator", Role: "local-operator",
		Action: "admin.password_reset", Target: username, Outcome: "success",
		Message: "isolated acceptance admin recovery completed", CreatedAt: time.Now().UTC(),
	}); err != nil {
		// Keep the recovery credential available to the local caller; surface only
		// a generic audit error and never include the generated secret in errors.
		fmt.Fprintln(os.Stdout, password)
		fatal(errors.New("password rotated but recovery audit write failed"))
	}
	// The caller must capture stdout in a private process buffer; never log it.
	fmt.Fprintln(os.Stdout, password)
}

// issueAgentToken rotates a host's one-time Agent enrollment token from the
// server console, for re-enrolling an Agent without a browser session. The
// result is printed as JSON on stdout for the caller to pipe straight into
// "server-panel-agent register --token-stdin"; it is never logged.
func issueAgentToken(dsn, hostID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runtime, err := postgres.OpenRuntime(ctx, dsn, os.Getenv("PANEL_POSTGRES_SCHEMA_PATH"), false)
	if err != nil {
		fatal(err)
	}
	defer runtime.Close()
	host, err := hosts.NewPostgresRepository(runtime.DB).Get(hostID)
	if err != nil {
		fatal(fmt.Errorf("host %s: %w", hostID, err))
	}
	_, agentID, token, err := agent.NewPostgresRepository(runtime.DB).Issue(ctx, host, 15*time.Minute)
	if err != nil {
		fatal(err)
	}
	auditService := newAuditService(runtime.DB)
	if err = auditService.Record(ctx, audit.Event{
		UserID: "local-operator", Username: "server-console", Role: "local-operator",
		Action: "agent.enrollment_issued", HostID: host.ID, Target: host.Name, Outcome: "success",
		Message: "Agent enrollment issued from the server console", CreatedAt: time.Now().UTC(),
	}); err != nil {
		fatal(fmt.Errorf("enrollment token issued but audit write failed: %w", err))
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"hostId": host.ID, "agentId": agentID, "token": token})
}

func fatal(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(1)
}
