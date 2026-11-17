//go:build windows

package logship

import "os"

// fileID is empty on Windows, where files are not followed (the event log
// is read instead); only truncation is detected.
func fileID(info os.FileInfo) string { return "" }
