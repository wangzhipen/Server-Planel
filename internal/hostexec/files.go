package hostexec

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// MaxEditBytes bounds a file the AI reads or rewrites in one piece.
const MaxEditBytes = 96 << 10

var (
	ErrFileTooLarge = errors.New("file is larger than 96 KiB")
	ErrFileMissing  = errors.New("file does not exist")
	ErrNotRegular   = errors.New("path is not a regular file")
)

// FileWriter replaces a file atomically on an Agent host, keeping its owner
// and permissions (deployment.AgentFileWorkspace).
type FileWriter interface {
	Write(ctx context.Context, user hosts.User, hostID, remotePath string, data []byte) error
}

// FileState is a read of one file.
type FileState struct {
	Exists bool
	Data   []byte
	Digest string
}

// Digest is the hex SHA-256 used to detect a file that changed between a
// confirmation and its execution.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ReadFile reads a regular file of at most MaxEditBytes through the host's
// shell. A missing file is reported as Exists=false, not as an error.
func (e *Executor) ReadFile(ctx context.Context, user hosts.User, hostID, file string) (FileState, error) {
	quoted := shellQuote(file)
	command := "if [ ! -e " + quoted + " ]; then echo MISSING; elif [ ! -f " + quoted + " ]; then echo NOTFILE; " +
		"elif [ $(wc -c < " + quoted + ") -gt " + fmt.Sprint(MaxEditBytes) + " ]; then echo TOOLARGE; else echo OK; base64 < " + quoted + " | tr -d '\\n'; echo; fi"
	result, err := e.Run(ctx, user, hostID, command, 30*time.Second)
	if err != nil {
		return FileState{}, err
	}
	output := strings.TrimSpace(result.Output)
	status, body, _ := strings.Cut(output, "\n")
	switch strings.TrimSpace(status) {
	case "MISSING":
		return FileState{Digest: Digest(nil)}, nil
	case "NOTFILE":
		return FileState{}, ErrNotRegular
	case "TOOLARGE":
		return FileState{}, ErrFileTooLarge
	case "OK":
	default:
		return FileState{}, fmt.Errorf("could not read %s: %s", file, strings.TrimSpace(truncateText(output, 300)))
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
	if err != nil {
		return FileState{}, fmt.Errorf("could not decode %s", file)
	}
	return FileState{Exists: true, Data: data, Digest: Digest(data)}, nil
}

// WriteFile replaces file with data. Agent hosts use the Agent's atomic
// write; Direct hosts write a temporary file next to it over SSH, copy the
// original's mode and owner, and rename it into place.
func (e *Executor) WriteFile(ctx context.Context, user hosts.User, hostID, file string, data []byte) error {
	if len(data) > MaxEditBytes {
		return ErrFileTooLarge
	}
	if e == nil || e.Hosts == nil {
		return ErrUnavailable
	}
	host, err := e.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return hosts.ErrDenied
	}
	if strings.EqualFold(host.ConnectionMode, "agent") {
		if e.Files == nil {
			return ErrUnavailable
		}
		return e.Files.Write(ctx, user, hostID, file, data)
	}
	quoted := shellQuote(file)
	dir := shellQuote(path.Dir(file))
	command := "set -e; t=$(mktemp " + dir + "/.panel-edit.XXXXXX); printf %s '" + base64.StdEncoding.EncodeToString(data) + "' | base64 -d > \"$t\"; " +
		"if [ -e " + quoted + " ]; then chmod --reference=" + quoted + " \"$t\"; chown --reference=" + quoted + " \"$t\" 2>/dev/null || true; else chmod 644 \"$t\"; fi; mv -f \"$t\" " + quoted
	result, err := e.runDirect(ctx, user, host.ID, command, 60*time.Second)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("write failed: %s", strings.TrimSpace(truncateText(result.Output, 300)))
	}
	return nil
}

func truncateText(value string, limit int) string {
	if runes := []rune(value); len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return value
}
