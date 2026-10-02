package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func postgresToolCommand(ctx context.Context, dsn, binary, defaultBinary string, args ...string) (*exec.Cmd, error) {
	connection, err := parseConnection(dsn)
	if err != nil {
		return nil, err
	}
	binary = strings.TrimSpace(binary)
	if binary == "" {
		binary, err = exec.LookPath(defaultBinary)
		if err != nil {
			return nil, errors.New("required PostgreSQL backup utility is unavailable")
		}
	}
	command := exec.CommandContext(ctx, binary, args...)
	command.Env = connection.Environment()
	return command, nil
}

func createPostgresBackup(ctx context.Context, dsn, destination, pgDump string) error {
	destination, err := absoluteRegularPath(destination, false)
	if err != nil {
		return fmt.Errorf("PostgreSQL backup destination is invalid: %w", err)
	}
	if _, err := os.Lstat(destination); err == nil {
		return errors.New("PostgreSQL backup destination already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.New("PostgreSQL backup destination cannot be inspected")
	}
	parentInfo, err := os.Lstat(filepath.Dir(destination))
	if err != nil || !parentInfo.IsDir() || parentInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("PostgreSQL backup parent must be an existing non-symlink directory")
	}
	partial := destination + ".partial"
	output, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("create protected PostgreSQL backup staging file: %w", err)
	}
	command, err := postgresToolCommand(ctx, dsn, pgDump, "pg_dump", "--format=custom", "--no-owner", "--no-privileges")
	if err != nil {
		_ = output.Close()
		return err
	}
	command.Stdout = output
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		_ = output.Close()
		return fmt.Errorf("pg_dump failed: %w", err)
	}
	if err := output.Sync(); err != nil {
		_ = output.Close()
		return fmt.Errorf("flush PostgreSQL backup: %w", err)
	}
	if err := output.Close(); err != nil {
		return fmt.Errorf("close PostgreSQL backup: %w", err)
	}
	info, err := os.Stat(partial)
	if err != nil || info.Size() == 0 {
		return errors.New("PostgreSQL backup output is empty")
	}
	if err := os.Rename(partial, destination); err != nil {
		return fmt.Errorf("publish PostgreSQL backup: %w", err)
	}
	return nil
}

func restorePostgresBackup(ctx context.Context, dsn, source, pgRestore string) error {
	source, err := absoluteRegularPath(source, true)
	if err != nil {
		return fmt.Errorf("PostgreSQL backup source is invalid: %w", err)
	}
	command, err := postgresToolCommand(ctx, dsn, pgRestore, "pg_restore",
		"--clean", "--if-exists", "--exit-on-error", "--no-owner", "--no-privileges", "--single-transaction", source)
	if err != nil {
		return err
	}
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("pg_restore failed: %w", err)
	}
	return nil
}

func absoluteRegularPath(value string, mustExist bool) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || !filepath.IsAbs(value) || strings.HasPrefix(value, `\\`) || strings.HasPrefix(value, "//") {
		return "", errors.New("an absolute local path is required")
	}
	value = filepath.Clean(value)
	info, err := os.Lstat(value)
	if mustExist {
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("path must be a local regular file")
		}
	} else if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("path must not be a symlink")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return value, nil
}
