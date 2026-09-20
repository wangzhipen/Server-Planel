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
	sslmode := parsed.Query().Get("sslmode")
	if sslmode == "" {
		sslmode = "prefer"
	}
	return []string{"PGHOST=" + host, "PGPORT=" + port, "PGDATABASE=" + database, "PGUSER=" + user, "PGPASSWORD=" + password, "PGSSLMODE=" + sslmode}, nil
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
	cmd := exec.CommandContext(ctx, "pg_restore", "--clean", "--if-exists", "--no-owner", "--no-privileges", "--dbname", database, backupPath)
	cmd.Env = append(filteredPGEnvironment(), env...)
	if output, err := cmd.CombinedOutput(); err != nil {
		_ = output
		return fmt.Errorf("pg_restore failed: %w", err)
	}
	return nil
}

func filteredPGEnvironment() []string {
	result := make([]string, 0, len(os.Environ())+6)
	for _, item := range os.Environ() {
		upper := strings.ToUpper(item)
		if strings.HasPrefix(upper, "PGHOST=") || strings.HasPrefix(upper, "PGPORT=") || strings.HasPrefix(upper, "PGDATABASE=") || strings.HasPrefix(upper, "PGUSER=") || strings.HasPrefix(upper, "PGPASSWORD=") || strings.HasPrefix(upper, "PGSSLMODE=") || strings.HasPrefix(upper, "PANEL_DATABASE_URL=") {
			continue
		}
		result = append(result, item)
	}
	return result
}
