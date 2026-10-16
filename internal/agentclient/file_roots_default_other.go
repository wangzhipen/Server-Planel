//go:build !windows

package agentclient

// DefaultFileRoots is empty off Windows: Linux Agents use the roots chosen at
// install time plus the fixed panel workspaces.
func DefaultFileRoots() []string { return nil }
