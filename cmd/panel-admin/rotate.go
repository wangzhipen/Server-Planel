package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/keyrotate"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
)

const rotateUsage = `usage: server-panel-admin rotate-key [--apply]

Moves every stored secret (host credentials, AI keys, two-factor secrets,
notification and backup credentials, ...) to a new master key and re-signs
the audit log chain, in one database transaction. Without --apply it is a
dry run that changes nothing. With --apply, stop the panel first
(systemctl stop server-panel); the new key is written to
/etc/server-panel.env, the previous file is kept beside it, and the key is
never printed. Set PANEL_NEW_CREDENTIAL_ENCRYPTION_KEY to choose the key.`

// rotateKey runs "rotate-key". It returns the exit message.
func rotateKey(args []string) error {
	apply := false
	switch {
	case len(args) == 0:
	case len(args) == 1 && args[0] == "--apply":
		apply = true
	default:
		return errors.New(rotateUsage)
	}
	dsn := strings.TrimSpace(os.Getenv("PANEL_DATABASE_URL"))
	if dsn == "" {
		dsn = envFileValue(panelEnvFile, "PANEL_DATABASE_URL")
	}
	oldKey := strings.TrimSpace(os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY"))
	if oldKey == "" {
		oldKey = envFileValue(panelEnvFile, "PANEL_CREDENTIAL_ENCRYPTION_KEY")
	}
	if dsn == "" || oldKey == "" {
		return errors.New("PANEL_DATABASE_URL and PANEL_CREDENTIAL_ENCRYPTION_KEY are needed, from the environment or " + panelEnvFile)
	}
	if apply && panelRunning() {
		return errors.New("stop the panel first: systemctl stop server-panel (it would keep writing with the old key)")
	}
	newKey := strings.TrimSpace(os.Getenv("PANEL_NEW_CREDENTIAL_ENCRYPTION_KEY"))
	if newKey == "" {
		generated, err := keyrotate.NewKey()
		if err != nil {
			return err
		}
		newKey = generated
	}
	resealer, err := keyrotate.NewResealer(oldKey, newKey)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	runtime, err := postgres.OpenRuntime(ctx, dsn, os.Getenv("PANEL_POSTGRES_SCHEMA_PATH"), false)
	if err != nil {
		return err
	}
	defer runtime.Close()
	tx, err := runtime.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	report, err := keyrotate.Rotate(ctx, tx, keyrotate.Dialect{Postgres: true}, resealer)
	if err != nil {
		return err
	}
	chained, err := audit.RekeyPostgres(ctx, tx, audit.ChainKey(oldKey), audit.ChainKey(newKey))
	if err != nil {
		return err
	}
	hostChained, err := logaudit.Rekey(ctx, tx, audit.ChainKey(oldKey), audit.ChainKey(newKey))
	if err != nil {
		return err
	}
	total := 0
	for _, item := range report {
		fmt.Printf("%s.%s: %d\n", item.Table, item.Name, item.Values)
		total += item.Values
	}
	fmt.Printf("secrets: %d, audit records re-signed: %d, host audit events re-signed: %d\n", total, chained, hostChained)
	if !apply {
		fmt.Println("dry run: nothing was changed. Stop the panel and run again with --apply.")
		return nil
	}
	staged, kept, err := stageEnvFile(panelEnvFile, newKey)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(staged)
		return err
	}
	if err := os.Rename(staged, panelEnvFile); err != nil {
		return fmt.Errorf("the database now uses the new key, but %s could not be replaced (%v): move %s over it before starting the panel", panelEnvFile, err, staged)
	}
	fmt.Printf("done. The previous environment file (with the old key) is %s; delete it once the panel works. Start the panel: systemctl start server-panel\n", kept)
	return nil
}

// panelRunning reports whether the panel service is active.
func panelRunning() bool {
	return exec.Command("systemctl", "is-active", "--quiet", "server-panel").Run() == nil
}

// stageEnvFile writes path with the new key to a file beside it and keeps a
// copy of the current file, both readable by root only. The caller renames
// the staged file into place once the database has committed.
func stageEnvFile(path, newKey string) (staged, kept string, err error) {
	current, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	lines := strings.Split(string(current), "\n")
	replaced := false
	for index, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "PANEL_CREDENTIAL_ENCRYPTION_KEY=") {
			lines[index], replaced = "PANEL_CREDENTIAL_ENCRYPTION_KEY="+newKey, true
		}
	}
	if !replaced {
		return "", "", errors.New(path + " has no PANEL_CREDENTIAL_ENCRYPTION_KEY line")
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	kept = path + ".before-key-rotation-" + stamp
	if err := os.WriteFile(kept, current, 0o600); err != nil {
		return "", "", err
	}
	staged = filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".rotating-"+stamp)
	file, err := os.OpenFile(staged, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", "", err
	}
	if _, err = file.WriteString(strings.Join(lines, "\n")); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(staged)
		return "", "", err
	}
	return staged, kept, nil
}
