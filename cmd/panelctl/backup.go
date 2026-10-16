package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
)

const backupUsage = "usage: panelctl backup encrypt|decrypt --in FILE --out FILE | backup verify-db --dump FILE [--pg-restore BIN] [--psql BIN]\n" +
	"encrypt/decrypt read the passphrase from PANEL_BACKUP_PASSPHRASE or the first line of stdin; verify-db reads PANEL_DATABASE_URL"

// backupCommand serves deploy/panel-restore.sh: it opens bundles that were
// encrypted for download and proves a database dump restores.
func backupCommand(args []string, input io.Reader, output io.Writer) error {
	if len(args) == 0 {
		return errors.New(backupUsage)
	}
	switch args[0] {
	case "decrypt":
		return backupCrypt(false, args[1:], input, output)
	case "encrypt":
		return backupCrypt(true, args[1:], input, output)
	case "verify-db":
		return backupVerifyDB(args[1:], output)
	default:
		return errors.New(backupUsage)
	}
}

func backupCrypt(encrypt bool, args []string, input io.Reader, output io.Writer) error {
	f := flag.NewFlagSet("backup crypt", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	in := f.String("in", "", "input bundle")
	out := f.String("out", "", "output bundle")
	if err := f.Parse(args); err != nil || *in == "" || *out == "" {
		return errors.New(backupUsage)
	}
	passphrase := os.Getenv("PANEL_BACKUP_PASSPHRASE")
	if passphrase == "" {
		line, err := bufio.NewReader(input).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("需要备份口令（PANEL_BACKUP_PASSPHRASE 或标准输入）")
		}
		passphrase = strings.TrimRight(line, "\r\n")
	}
	source, err := os.Open(*in)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	crypt := panelbackup.Decrypt
	if encrypt {
		crypt = panelbackup.Encrypt
	}
	if err := crypt(target, source, passphrase); err != nil {
		target.Close()
		os.Remove(*out)
		return err
	}
	if err := target.Close(); err != nil {
		os.Remove(*out)
		return err
	}
	fmt.Fprintln(output, "done")
	return nil
}

func backupVerifyDB(args []string, output io.Writer) error {
	f := flag.NewFlagSet("backup verify-db", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	dump := f.String("dump", "", "custom-format database dump")
	pgRestore := f.String("pg-restore", "", "pg_restore executable")
	psql := f.String("psql", "", "psql executable")
	if err := f.Parse(args); err != nil || *dump == "" {
		return errors.New(backupUsage)
	}
	dsn := strings.TrimSpace(os.Getenv("PANEL_DATABASE_URL"))
	if dsn == "" {
		return errors.New("PANEL_DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	report, err := panelbackup.VerifyDump(ctx, dsn, *dump, postgres.RestoreOptions{PGRestoreExecutable: *pgRestore, PSQLExecutable: *psql})
	if err != nil {
		return err
	}
	fmt.Fprintf(output, "restore check passed: %d tables", report.Tables)
	for _, table := range []string{"users", "hosts", "agents", "audit_events", "settings"} {
		if count, ok := report.Rows[table]; ok {
			fmt.Fprintf(output, ", %s=%d", table, count)
		}
	}
	fmt.Fprintln(output)
	return nil
}
