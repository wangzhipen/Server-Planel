//go:build !windows

package main

// openAgentLog is a no-op: Linux Agents log to the journal.
func openAgentLog(string) {}
