package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// BackupMetadata is the durable verification record for a pg_dump artifact.
// It intentionally excludes connection strings and credentials.
type BackupMetadata struct {
	Path          string    `json:"path"`
	SHA256        string    `json:"sha256"`
	Size          int64     `json:"size"`
	SchemaVersion int       `json:"schemaVersion"`
	CreatedAt     time.Time `json:"createdAt"`
}

type BackupOptions struct {
	Executable    string
	Output        string
	SchemaVersion int
}

type RestoreOptions struct {
	PGRestoreExecutable string
	PSQLExecutable      string
}

func BuildDumpArgs(options BackupOptions) ([]string, error) {
	if strings.TrimSpace(options.Output) == "" {
		return nil, errors.New("backup output path is required")
	}
	executable := strings.TrimSpace(options.Executable)
	if executable == "" {
		executable = "pg_dump"
	}
	return []string{executable, "--format=custom", "--no-owner", "--no-privileges", "--file", options.Output}, nil
}

// pgEnvFromDSN transfers connection fields through environment variables so
// passwords never appear in pg_dump/pg_restore argv or logs.
func pgEnvFromDSN(raw string) ([]string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return nil, ErrInvalidDSN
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
		return nil, ErrInvalidDSN
	}
	database := strings.TrimPrefix(parsed.Path, "/")
	if database == "" {
		database = parsed.Query().Get("dbname")
	}
	if database == "" {
		return nil, ErrInvalidDSN
	}
	user, password := "", ""
	if parsed.User != nil {
		user = parsed.User.Username()
		password, _ = parsed.User.Password()
	}
	if user == "" {
		user = parsed.Query().Get("user")
	}
	if password == "" {
		password = parsed.Query().Get("password")
	}
	sslmode := parsed.Query().Get("sslmode")
	if sslmode == "" {
		sslmode = "prefer"
	}
	env := []string{"PGHOST=" + host, "PGPORT=" + port, "PGDATABASE=" + database, "PGUSER=" + user, "PGPASSWORD=" + password, "PGSSLMODE=" + sslmode}
	for param, envKey := range map[string]string{"sslrootcert": "PGSSLROOTCERT", "sslcert": "PGSSLCERT", "sslkey": "PGSSLKEY"} {
		if value := strings.TrimSpace(parsed.Query().Get(param)); value != "" {
			env = append(env, envKey+"="+value)
		}
	}
	return env, nil
}

func RunDump(ctx context.Context, dsn string, options BackupOptions) (BackupMetadata, error) {
	args, err := BuildDumpArgs(options)
	if err != nil {
		return BackupMetadata{}, err
	}
	env, err := pgEnvFromDSN(dsn)
	if err != nil {
		return BackupMetadata{}, err
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(filteredPGEnvironment(), env...)
	if output, err := cmd.CombinedOutput(); err != nil {
		_ = output // pg_dump output is intentionally not returned: it may contain DSN details.
		return BackupMetadata{}, fmt.Errorf("pg_dump failed: %w", err)
	}
	return ComputeBackupMetadata(options.Output, options.SchemaVersion)
}

func ComputeBackupMetadata(path string, schemaVersion int) (BackupMetadata, error) {
	f, err := os.Open(path)
	if err != nil {
		return BackupMetadata{}, err
	}
	defer f.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, f)
	if err != nil {
		return BackupMetadata{}, err
	}
	stat, err := f.Stat()
	if err != nil {
		return BackupMetadata{}, err
	}
	if size != stat.Size() {
		return BackupMetadata{}, errors.New("backup size changed while hashing")
	}
	return BackupMetadata{Path: path, SHA256: hex.EncodeToString(hash.Sum(nil)), Size: size, SchemaVersion: schemaVersion, CreatedAt: time.Now().UTC()}, nil
}

func VerifyBackup(path, expectedSHA string, expectedSize int64) error {
	metadata, err := ComputeBackupMetadata(path, 0)
	if err != nil {
		return err
	}
	if expectedSHA != "" && !strings.EqualFold(metadata.SHA256, expectedSHA) {
		return errors.New("backup SHA256 mismatch")
	}
	if expectedSize >= 0 && metadata.Size != expectedSize {
		return errors.New("backup size mismatch")
	}
	return nil
}

func RunRestore(ctx context.Context, dsn, backupPath string) error {
	return RunRestoreWithOptions(ctx, dsn, backupPath, RestoreOptions{})
}

// RunRestoreWithOptions restores a custom-format snapshot inside a single
// PostgreSQL transaction. It first drops current foreign keys so additive
// constraints introduced after the snapshot do not block pg_restore's clean
// phase; any restore error rolls the entire operation back.
func RunRestoreWithOptions(ctx context.Context, dsn, backupPath string, options RestoreOptions) error {
	if strings.TrimSpace(backupPath) == "" {
		return errors.New("backup path is required")
	}
	env, err := pgEnvFromDSN(dsn)
	if err != nil {
		return err
	}
	parsed, _ := url.Parse(strings.TrimSpace(dsn))
	database := strings.TrimPrefix(parsed.Path, "/")
	if database == "" {
		database = parsed.Query().Get("dbname")
	}
	if database == "" {
		return ErrInvalidDSN
	}
	pgRestore := strings.TrimSpace(options.PGRestoreExecutable)
	if pgRestore == "" {
		pgRestore = "pg_restore"
	}
	psql := strings.TrimSpace(options.PSQLExecutable)
	if psql == "" {
		psql = "psql"
	}

	restoreCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	restoreCmd := exec.CommandContext(restoreCtx, pgRestore, restorePGArgs(backupPath)...)
	restoreCmd.Env = append(filteredPGEnvironment(), env...)
	restoreStdout, err := restoreCmd.StdoutPipe()
	if err != nil {
		return errors.New("could not prepare PostgreSQL restore stream")
	}
	restoreCmd.Stderr = io.Discard

	psqlCmd := exec.CommandContext(restoreCtx, psql, restorePSQLArgs(database)...)
	psqlCmd.Env = append(filteredPGEnvironment(), env...)
	psqlCmd.Stdout = io.Discard
	psqlCmd.Stderr = io.Discard
	psqlInput, err := psqlCmd.StdinPipe()
	if err != nil {
		return errors.New("could not prepare PostgreSQL restore transaction")
	}
	if err := psqlCmd.Start(); err != nil {
		_ = psqlInput.Close()
		return errors.New("could not start PostgreSQL restore transaction")
	}
	if err := restoreCmd.Start(); err != nil {
		_ = psqlInput.Close()
		_ = psqlCmd.Wait()
		return errors.New("could not start PostgreSQL restore utility")
	}

	type restoreResult struct {
		copyErr    error
		restoreErr error
		closeErr   error
	}
	streamDone := make(chan restoreResult, 1)
	go func() {
		result := restoreResult{}
		if _, result.copyErr = io.WriteString(psqlInput, restoreForeignKeyResetSQL); result.copyErr == nil {
			_, result.copyErr = io.Copy(psqlInput, restoreStdout)
		}
		result.restoreErr = restoreCmd.Wait()
		if result.restoreErr != nil && result.copyErr == nil {
			// Keep stdin open until the archive reader has exited. An invalid
			// statement then forces psql's --single-transaction to roll back.
			_, result.copyErr = io.WriteString(psqlInput, "\nSELECT 1/0;\n")
		}
		if result.copyErr != nil {
			cancel()
		}
		result.closeErr = psqlInput.Close()
		streamDone <- result
	}()

	psqlErr := psqlCmd.Wait()
	if psqlErr != nil {
		cancel()
	}
	streamResult := <-streamDone
	if psqlErr != nil || streamResult.copyErr != nil || streamResult.restoreErr != nil || streamResult.closeErr != nil {
		return errors.New("PostgreSQL restore failed; the transaction was rolled back")
	}
	return nil
}

func restorePGArgs(backupPath string) []string {
	return []string{"--clean", "--if-exists", "--exit-on-error", "--no-owner", "--no-privileges", "--file=-", backupPath}
}

func restorePSQLArgs(database string) []string {
	return []string{"--no-psqlrc", "--set=ON_ERROR_STOP=1", "--single-transaction", "--dbname", database}
}

const restoreForeignKeyResetSQL = `DO $panel_snapshot_restore$
DECLARE item record;
BEGIN
  FOR item IN
    SELECT n.nspname, r.relname, c.conname
      FROM pg_constraint c
      JOIN pg_class r ON r.oid = c.conrelid
      JOIN pg_namespace n ON n.oid = r.relnamespace
     WHERE c.contype = 'f'
       AND n.nspname NOT LIKE 'pg_%'
       AND n.nspname <> 'information_schema'
     ORDER BY n.nspname, r.relname, c.conname
  LOOP
    EXECUTE format('ALTER TABLE %I.%I DROP CONSTRAINT %I', item.nspname, item.relname, item.conname);
  END LOOP;
END
$panel_snapshot_restore$;
`

func filteredPGEnvironment() []string {
	result := make([]string, 0, len(os.Environ())+6)
	for _, item := range os.Environ() {
		name, _, _ := strings.Cut(item, "=")
		upper := strings.ToUpper(name)
		if strings.HasPrefix(upper, "PG") || strings.HasPrefix(upper, "PANEL_DATABASE_URL") {
			continue
		}
		result = append(result, item)
	}
	return result
}
