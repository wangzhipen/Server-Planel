// Package shellquote is the one place the panel quotes values for a shell.
package shellquote

import "strings"

// Quote makes value one word for a POSIX shell: it is wrapped in single
// quotes, and each single quote inside becomes '\” (close, escaped quote,
// reopen). Nothing inside single quotes is expanded, so any bytes are safe,
// including newlines and bytes that are not UTF-8.
func Quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// PowerShell makes value one literal string for PowerShell: single quotes,
// with each single quote inside doubled.
func PowerShell(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// Join quotes each value and joins them with spaces.
func Join(values ...string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = Quote(value)
	}
	return strings.Join(quoted, " ")
}
