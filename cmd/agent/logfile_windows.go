//go:build windows

package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
)

// openAgentLog sends the standard logger and fatal crash reports to
// %ProgramData%\ServerPanel\Agent\<name>.log. A Windows service and the
// desktop helper have no console, so without it their errors are lost. The
// file is rotated once it passes 5 MB.
func openAgentLog(name string) {
	root := os.Getenv("ProgramData")
	if root == "" {
		root = `C:\ProgramData`
	}
	path := filepath.Join(root, "ServerPanel", "Agent", name+".log")
	if info, err := os.Stat(path); err == nil && info.Size() > 5<<20 {
		_ = os.Rename(path, path+".1")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	log.SetOutput(file)
	_ = debug.SetCrashOutput(file, debug.CrashOptions{})
}
