//go:build linux

package main

import "golang.org/x/sys/unix"

// Terminal children must not be able to ptrace the parent into invoking a
// privileged broker. exec resets dumpability for the unprivileged child.
func protectAgentProcess() error { return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) }
