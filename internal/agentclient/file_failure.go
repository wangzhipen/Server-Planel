package agentclient

import (
	"errors"
	"io/fs"
	"strings"
	"syscall"
)

// fileFailure is the file session's error for a failed read or write, with
// the reason when it is a common one, so the panel can say why instead of
// only "failed" (F-02, 2026-11 inspection). The reasons are fixed words; the
// panel translates them. No path or system text is passed on.
func fileFailure(op string, err error) string {
	text := "file " + op + " failed"
	if reason := fileFailureReason(err); reason != "" {
		text += ": " + reason
	}
	return text
}

func fileFailureReason(err error) string {
	if err == nil {
		return ""
	}
	message := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "not found"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, syscall.EISDIR) || strings.Contains(message, "is a directory"):
		return "is a directory"
	case errors.Is(err, syscall.EROFS) || strings.Contains(message, "read-only file system"):
		return "read-only file system"
	case errors.Is(err, syscall.ENOSPC) || strings.Contains(message, "no space left") || strings.Contains(message, "not enough space on the disk"):
		return "no space left"
	}
	return ""
}
