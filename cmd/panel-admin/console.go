package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

const panelEnvFile = "/etc/server-panel.env"

// newAuditService writes into the panel's audit hash chain, keyed like the
// panel's own records (PANEL_CREDENTIAL_ENCRYPTION_KEY from the environment
// or the env file); records with another key would break the chain.
func newAuditService(db *sql.DB) *audit.Service {
	service := audit.NewService(audit.NewPostgresStore(db))
	key := strings.TrimSpace(os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY"))
	if key == "" {
		key = envFileValue(panelEnvFile, "PANEL_CREDENTIAL_ENCRYPTION_KEY")
	}
	service.SetChainKey(audit.ChainKey(key))
	return service
}

const usage = `usage: server-panel-admin reset-password <user> | reset-mfa <user> | allow-all-addresses | create-first-admin [user] | rotate-key [--apply]`

// parseCommand maps a console subcommand to the PANEL_ADMIN_ACTION it runs.
func parseCommand(args []string) (action, user string, ok bool) {
	if len(args) == 0 {
		return "", "", false
	}
	switch args[0] {
	case "reset-password", "reset-mfa":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return "", "", false
		}
		return args[0], strings.TrimSpace(args[1]), true
	case "allow-all-addresses":
		if len(args) != 1 {
			return "", "", false
		}
		return args[0], "", true
	case "create-first-admin":
		// install.sh: the first administrator, "admin" unless named.
		switch {
		case len(args) == 1:
			return args[0], "admin", true
		case len(args) == 2 && strings.TrimSpace(args[1]) != "":
			return args[0], strings.TrimSpace(args[1]), true
		}
		return "", "", false
	}
	return "", "", false
}

// envFileValue reads KEY=value from a systemd environment file.
func envFileValue(path, key string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	value := ""
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if rest, found := strings.CutPrefix(line, key+"="); found {
			value = strings.Trim(strings.TrimSpace(rest), `"'`)
		}
	}
	return value
}

// allowAllAddresses empties the sign-in address allowlist: the way back in
// for an administrator whose address is no longer on it.
func allowAllAddresses(dsn string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runtime, err := postgres.OpenRuntime(ctx, dsn, os.Getenv("PANEL_POSTGRES_SCHEMA_PATH"), false)
	if err != nil {
		fatal(err)
	}
	defer runtime.Close()
	service := settings.NewService(settings.NewPostgresStore(runtime.DB))
	before, err := clearAllowlist(ctx, service)
	if err != nil {
		fatal(err)
	}
	auditService := newAuditService(runtime.DB)
	if err = auditService.Record(ctx, audit.Event{
		UserID: "local-admin-recovery", Username: "local-operator", Role: "local-operator",
		Action: "security.allowlist_cleared", Target: "sign-in", Outcome: "success",
		Message: fmt.Sprintf("sign-in address allowlist (%d entries) cleared from the server console", before), CreatedAt: time.Now().UTC(),
	}); err != nil {
		fatal(errors.New("the allowlist was cleared but the audit write failed"))
	}
	fmt.Printf("sign-in is allowed from every address again (%d entries removed; the secure entrance is off)\n", before)
}

// clearAllowlist removes every allowed network and the secure entrance path,
// keeping the rest of the policy. It returns how many networks were listed.
func clearAllowlist(ctx context.Context, service *settings.Service) (int, error) {
	policy, err := service.SecurityPolicy(ctx)
	if err != nil {
		return 0, err
	}
	before := len(policy.AllowedNetworks)
	policy.AllowedNetworks = []string{}
	policy.EntrancePath = ""
	if _, err := service.SaveSecurityPolicy(ctx, policy); err != nil {
		return 0, err
	}
	return before, nil
}
